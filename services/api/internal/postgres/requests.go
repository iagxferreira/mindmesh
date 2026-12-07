package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/usecase"
)

// selectRequest takes $1 tenant, $2 viewing user (NULL for agents) and $3 now.
const selectRequest = `
	SELECT r.id, r.status, r.title, r.body, r.agent_id, r.agent_name, r.owner_id, o.name,
		r.addressee_id, a.name, r.answer_body, r.responder_id, p.name, r.answered_at, d.until, r.created_at
	FROM app.requests AS r
	JOIN app.users AS o ON o.tenant_id = r.tenant_id AND o.id = r.owner_id
	LEFT JOIN app.users AS a ON a.tenant_id = r.tenant_id AND a.id = r.addressee_id
	LEFT JOIN app.users AS p ON p.tenant_id = r.tenant_id AND p.id = r.responder_id
	LEFT JOIN app.request_deferrals AS d
		ON d.tenant_id = r.tenant_id AND d.request_id = r.id AND d.user_id = $2::uuid AND d.until > $3::timestamptz
	WHERE r.tenant_id = $1`

// visibleTo: workspace requests for everyone, addressed ones for the addressee
// and the asking agent's owner.
const visibleTo = " AND (r.addressee_id IS NULL OR r.addressee_id = $2::uuid OR r.owner_id = $2::uuid)"

func scanRequest(row pgx.CollectableRow) (usecase.Request, error) {
	var r usecase.Request
	var addresseeID, addresseeName, answer, responderID, responderName *string
	var answeredAt *time.Time
	err := row.Scan(&r.ID, &r.Status, &r.Title, &r.Body, &r.AgentID, &r.AgentName, &r.Owner.ID, &r.Owner.Name,
		&addresseeID, &addresseeName, &answer, &responderID, &responderName, &answeredAt, &r.DeferredUntil, &r.CreatedAt)
	if err != nil {
		return r, err
	}
	if addresseeID != nil {
		r.Addressee = &usecase.Person{ID: *addresseeID, Name: *addresseeName}
	}
	if answer != nil {
		r.Answer = &usecase.Answer{Body: *answer, Responder: usecase.Person{ID: *responderID, Name: *responderName}, CreatedAt: *answeredAt}
	}
	return r, nil
}

func oneRequest(ctx context.Context, tx pgx.Tx, filter string, args ...any) (usecase.Request, error) {
	rows, err := tx.Query(ctx, selectRequest+filter, args...)
	if err != nil {
		return usecase.Request{}, err
	}
	request, err := pgx.CollectExactlyOneRow(rows, scanRequest)
	if errors.Is(err, pgx.ErrNoRows) {
		return usecase.Request{}, usecase.ErrNotFound
	}
	return request, err
}

func visibleRequest(ctx context.Context, tx pgx.Tx, v usecase.Viewer, id string) (usecase.Request, error) {
	return oneRequest(ctx, tx, " AND r.id = $4"+visibleTo, v.TenantID, v.UserID, v.Now, id)
}

// ListRequests returns visible requests, open first, then newest.
func (s *Store) ListRequests(ctx context.Context, v usecase.Viewer, limit int) ([]usecase.Request, error) {
	var requests []usecase.Request
	err := s.inTenantTx(ctx, v.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectRequest+visibleTo+
			" ORDER BY (r.status = 'open') DESC, r.created_at DESC, r.id DESC LIMIT $4", v.TenantID, v.UserID, v.Now, limit)
		if err != nil {
			return err
		}
		requests, err = pgx.CollectRows(rows, scanRequest)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("select requests: %w", err)
	}
	return requests, nil
}

// FindRequest returns one visible request.
func (s *Store) FindRequest(ctx context.Context, v usecase.Viewer, id string) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, v.TenantID, func(tx pgx.Tx) (err error) {
		request, err = visibleRequest(ctx, tx, v, id)
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("select request: %w", err)
	}
	return request, nil
}

// refusal explains why a conditional write matched nothing.
func refusal(ctx context.Context, tx pgx.Tx, v usecase.Viewer, id string) error {
	request, err := visibleRequest(ctx, tx, v, id)
	if err != nil {
		return err
	}
	if request.Addressee != nil && request.Addressee.ID != v.UserID {
		return usecase.ErrForbidden
	}
	return usecase.ErrRequestNotOpen
}

// CloseRequest is one conditional update, so concurrent answers cannot both win.
func (s *Store) CloseRequest(ctx context.Context, v usecase.Viewer, id, status, body string) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, v.TenantID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE app.requests SET status = $4, answer_body = $5, responder_id = $3, answered_at = $6
			WHERE tenant_id = $1 AND id = $2 AND status = 'open' AND (addressee_id IS NULL OR addressee_id = $3)`,
			v.TenantID, id, v.UserID, status, body, v.Now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refusal(ctx, tx, v, id)
		}
		request, err = visibleRequest(ctx, tx, v, id)
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("close request: %w", err)
	}
	return request, nil
}

// DeferRequest sets or clears the viewer's own deferral of an open request.
func (s *Store) DeferRequest(ctx context.Context, v usecase.Viewer, id string, until *time.Time) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, v.TenantID, func(tx pgx.Tx) error {
		// Lock the row so it cannot close while the deferral is written.
		var found string
		err := tx.QueryRow(ctx, `
			SELECT id FROM app.requests
			WHERE tenant_id = $1 AND id = $2 AND status = 'open' AND (addressee_id IS NULL OR addressee_id = $3)
			FOR NO KEY UPDATE`, v.TenantID, id, v.UserID).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal(ctx, tx, v, id)
		}
		if err != nil {
			return err
		}
		if until == nil {
			_, err = tx.Exec(ctx, "DELETE FROM app.request_deferrals WHERE tenant_id = $1 AND request_id = $2 AND user_id = $3", v.TenantID, id, v.UserID)
		} else {
			_, err = tx.Exec(ctx, `
				INSERT INTO app.request_deferrals (tenant_id, request_id, user_id, until) VALUES ($1, $2, $3, $4)
				ON CONFLICT (request_id, user_id) DO UPDATE SET until = EXCLUDED.until`, v.TenantID, id, v.UserID, *until)
		}
		if err != nil {
			return err
		}
		request, err = visibleRequest(ctx, tx, v, id)
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("defer request: %w", err)
	}
	return request, nil
}

// ListTeammates returns the agent's workspace members.
func (s *Store) ListTeammates(ctx context.Context, agent usecase.AgentIdentity) ([]usecase.Teammate, error) {
	var teammates []usecase.Teammate
	err := s.inTenantTx(ctx, agent.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT name, email, id = $2 FROM app.users WHERE tenant_id = $1 ORDER BY name, email", agent.TenantID, agent.OwnerID)
		if err != nil {
			return err
		}
		teammates, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t usecase.Teammate, err error) {
			err = row.Scan(&t.Name, &t.Email, &t.IsOwner)
			return t, err
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("select teammates: %w", err)
	}
	return teammates, nil
}

// CreateRequest records the agent's name from its own row.
func (s *Store) CreateRequest(ctx context.Context, agent usecase.AgentIdentity, in usecase.NewRequest, limit int) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, agent.TenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "requests:"+agent.AgentID); err != nil {
			return err
		}
		var open int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM app.requests WHERE tenant_id = $1 AND agent_id = $2 AND status = 'open'",
			agent.TenantID, agent.AgentID).Scan(&open); err != nil {
			return err
		}
		if open >= limit {
			return usecase.ErrRequestLimit
		}
		var addressee *string
		if in.AddresseeEmail != "" {
			err := tx.QueryRow(ctx, "SELECT id FROM app.users WHERE tenant_id = $1 AND email = $2", agent.TenantID, in.AddresseeEmail).Scan(&addressee)
			if errors.Is(err, pgx.ErrNoRows) {
				return usecase.ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		var id string
		err := tx.QueryRow(ctx, `
			INSERT INTO app.requests (tenant_id, agent_id, agent_name, owner_id, addressee_id, title, body, created_at)
			SELECT tenant_id, id, name, owner_id, $4, $5, $6, $7 FROM app.agents
			WHERE tenant_id = $1 AND id = $2 AND owner_id = $3
			RETURNING id`,
			agent.TenantID, agent.AgentID, agent.OwnerID, addressee, in.Title, in.Body, in.CreatedAt).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		request, err = oneRequest(ctx, tx, " AND r.id = $4", agent.TenantID, nil, in.CreatedAt, id)
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("insert request: %w", err)
	}
	return request, nil
}

// FindAgentRequest is limited to this agent's own requests, without deferrals.
func (s *Store) FindAgentRequest(ctx context.Context, agent usecase.AgentIdentity, id string) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, agent.TenantID, func(tx pgx.Tx) (err error) {
		request, err = oneRequest(ctx, tx, " AND r.id = $4 AND r.agent_id = $5 AND r.owner_id = $6",
			agent.TenantID, nil, time.Time{}, id, agent.AgentID, agent.OwnerID)
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("select agent request: %w", err)
	}
	return request, nil
}
