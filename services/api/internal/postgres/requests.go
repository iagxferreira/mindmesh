package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mindmesh.local/api/internal/usecase"
)

// approved holds when the request's named step was approved by a person.
func approved(step string) string {
	return `EXISTS (SELECT 1 FROM app.request_approvals AS g
		WHERE g.tenant_id = r.tenant_id AND g.request_id = r.id AND g.step = '` + step + `')`
}

// selectRequest takes $1 tenant, $2 viewing user (NULL for agents) and $3 now.
// replyShown is the viewer's rule for the reply: a hidden reply is never read.
func selectRequest(replyShown string) string {
	const recorded = ` FROM app.request_approvals AS x
		WHERE x.tenant_id = r.tenant_id AND x.request_id = r.id ORDER BY x.created_at, x.step)`
	return `
	SELECT r.id, r.kind, r.status, r.title, r.body, r.agent_id, r.agent_name, r.owner_id, o.name,
		r.addressee_id, a.name, reply.answer_body, reply.responder_id, p.name, reply.answered_at, d.until, r.created_at,
		ARRAY(SELECT x.step` + recorded + `,
		ARRAY(SELECT x.user_id::text` + recorded + `,
		ARRAY(SELECT x.created_at` + recorded + `
	FROM app.requests AS r
	JOIN app.users AS o ON o.tenant_id = r.tenant_id AND o.id = r.owner_id
	LEFT JOIN app.users AS a ON a.tenant_id = r.tenant_id AND a.id = r.addressee_id
	LEFT JOIN LATERAL (SELECT r.answer_body, r.responder_id, r.answered_at WHERE ` + replyShown + `) AS reply ON true
	LEFT JOIN app.users AS p ON p.tenant_id = r.tenant_id AND p.id = reply.responder_id
	LEFT JOIN app.request_deferrals AS d
		ON d.tenant_id = r.tenant_id AND d.request_id = r.id AND d.user_id = $2::uuid AND d.until > $3::timestamptz
	WHERE r.tenant_id = $1`
}

// The visibility table of fast-track-v2. People ($2): the requester's owner
// always sees the request and an agent reply from awaiting_acceptance; the
// addressee sees it once sending is approved, and the reply from awaiting_reply.
// Workspace requests are for everyone. A decline reason is part of the request.
var (
	personVisible = ` AND (r.owner_id = $2::uuid OR r.addressee_id IS NULL
		OR (r.addressee_id = $2::uuid AND (r.kind = 'person' OR ` + approved(usecase.RequestAwaitingSend) + `)))`
	personReply = `r.kind = 'person' OR r.status IN ('declined', 'awaiting_acceptance', 'answered')
		OR (r.status = 'awaiting_reply' AND r.addressee_id = $2::uuid)`
	// The requesting agent never reads a reply its owner has not accepted, nor a
	// decline reason its owner did not write for an agent request.
	requesterAgentReply = `(r.status = 'declined' AND (r.kind = 'person' OR r.responder_id = r.owner_id))
		OR (r.status = 'answered'
		AND (r.kind = 'person' OR ` + approved(usecase.RequestAwaitingAcceptance) + `))`
	// The addressee's agents ($4 owner, $5 agent) see an agent request only once
	// receipt is approved, and of the replies only their own pending draft.
	incomingVisible = ` AND r.kind = 'agent' AND r.addressee_id = $4 AND ` + approved(usecase.RequestAwaitingReceipt)
	incomingReply   = `r.status = 'declined' OR (r.status = 'awaiting_reply' AND r.reply_agent_id = $5)`
	// finishedAt is when the requesting side received the outcome.
	finishedAt = `COALESCE((SELECT g.created_at FROM app.request_approvals AS g
		WHERE g.tenant_id = r.tenant_id AND g.request_id = r.id AND g.step = 'awaiting_acceptance'), r.answered_at)`
)

func scanRequest(row pgx.CollectableRow) (usecase.Request, error) {
	var r usecase.Request
	var addresseeID, addresseeName, answer, responderID, responderName *string
	var answeredAt *time.Time
	var steps, approvers []string
	var approvedAt []time.Time
	err := row.Scan(&r.ID, &r.Kind, &r.Status, &r.Title, &r.Body, &r.AgentID, &r.AgentName, &r.Owner.ID, &r.Owner.Name,
		&addresseeID, &addresseeName, &answer, &responderID, &responderName, &answeredAt, &r.DeferredUntil, &r.CreatedAt,
		&steps, &approvers, &approvedAt)
	if err != nil {
		return r, err
	}
	if addresseeID != nil {
		r.Addressee = &usecase.Person{ID: *addresseeID, Name: *addresseeName}
	}
	if answer != nil {
		r.Answer = &usecase.Answer{Body: *answer, Responder: usecase.Person{ID: *responderID, Name: *responderName}, CreatedAt: *answeredAt}
	}
	r.Approvals = make([]usecase.Approval, len(steps))
	for i, step := range steps {
		r.Approvals[i] = usecase.Approval{Step: step, UserID: approvers[i], CreatedAt: approvedAt[i]}
	}
	return r, nil
}

func oneRequest(ctx context.Context, tx pgx.Tx, query string, args ...any) (usecase.Request, error) {
	rows, err := tx.Query(ctx, query, args...)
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
	return oneRequest(ctx, tx, selectRequest(personReply)+personVisible+" AND r.id = $4", v.TenantID, v.UserID, v.Now, id)
}

// ListRequests returns visible requests, unfinished first, then newest.
func (s *Store) ListRequests(ctx context.Context, v usecase.Viewer, limit int) ([]usecase.Request, error) {
	var requests []usecase.Request
	err := s.inTenantTx(ctx, v.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, selectRequest(personReply)+personVisible+
			" ORDER BY (r.status NOT IN ('answered', 'declined')) DESC, r.created_at DESC, r.id DESC LIMIT $4",
			v.TenantID, v.UserID, v.Now, limit)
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

// refusal explains why answering or deferring matched nothing: only the
// addressee, or anyone for workspace requests, may do either.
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

// waitedOn reports whether an unfinished agent request is waiting on the user.
func waitedOn(r usecase.Request, userID string) bool {
	switch r.Status {
	case usecase.RequestAwaitingSend, usecase.RequestAwaitingAcceptance:
		return r.Owner.ID == userID
	case usecase.RequestAwaitingReceipt, usecase.RequestOpen, usecase.RequestAwaitingReply:
		return r.Addressee != nil && r.Addressee.ID == userID
	}
	return false
}

// write runs one conditional write ($1 tenant, $2 request, $3 viewer). If it
// matched nothing, refuse explains why; otherwise the new state is returned.
func (s *Store) write(ctx context.Context, v usecase.Viewer, id string,
	change func(pgx.Tx) (bool, error), refuse func(pgx.Tx) error,
) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, v.TenantID, func(tx pgx.Tx) error {
		changed, err := change(tx)
		if err != nil {
			return err
		}
		if !changed {
			return refuse(tx)
		}
		request, err = visibleRequest(ctx, tx, v, id)
		return err
	})
	if err != nil {
		return usecase.Request{}, err
	}
	return request, nil
}

// AnswerRequest is one conditional update, so concurrent answers cannot both win.
func (s *Store) AnswerRequest(ctx context.Context, v usecase.Viewer, id, body string) (usecase.Request, error) {
	request, err := s.write(ctx, v, id, func(tx pgx.Tx) (bool, error) {
		tag, err := tx.Exec(ctx, `
			UPDATE app.requests
			SET status = CASE kind WHEN 'agent' THEN 'awaiting_acceptance' ELSE 'answered' END,
				answer_body = $4, responder_id = $3, answered_at = $5
			WHERE tenant_id = $1 AND id = $2 AND status = 'open' AND (addressee_id IS NULL OR addressee_id = $3)`,
			v.TenantID, id, v.UserID, body, v.Now)
		return tag.RowsAffected() == 1, err
	}, func(tx pgx.Tx) error { return refusal(ctx, tx, v, id) })
	if err != nil {
		return usecase.Request{}, fmt.Errorf("answer request: %w", err)
	}
	return request, nil
}

// DeclineRequest ends a request while the viewer is being waited on. The reason
// overwrites any unapproved reply, so the other side can never read it.
func (s *Store) DeclineRequest(ctx context.Context, v usecase.Viewer, id, reason string) (usecase.Request, error) {
	request, err := s.write(ctx, v, id, func(tx pgx.Tx) (bool, error) {
		tag, err := tx.Exec(ctx, `
			UPDATE app.requests SET status = 'declined', answer_body = $4, responder_id = $3, answered_at = $5
			WHERE tenant_id = $1 AND id = $2 AND CASE
				WHEN kind = 'person' THEN status = 'open' AND (addressee_id IS NULL OR addressee_id = $3)
				WHEN status IN ('awaiting_send', 'awaiting_acceptance') THEN owner_id = $3
				WHEN status IN ('awaiting_receipt', 'open', 'awaiting_reply') THEN addressee_id = $3
				ELSE false END`,
			v.TenantID, id, v.UserID, reason, v.Now)
		return tag.RowsAffected() == 1, err
	}, func(tx pgx.Tx) error {
		current, err := visibleRequest(ctx, tx, v, id)
		if err != nil {
			return err
		}
		if current.Kind == usecase.KindPerson {
			return refusal(ctx, tx, v, id)
		}
		finished := current.Status == usecase.RequestAnswered || current.Status == usecase.RequestDeclined
		if finished || waitedOn(current, v.UserID) {
			return usecase.ErrRequestNotOpen
		}
		return usecase.ErrForbidden
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("decline request: %w", err)
	}
	return request, nil
}

// ApproveRequest moves an agent request on only from the state the person was
// shown, and records the approval in the same transaction.
func (s *Store) ApproveRequest(ctx context.Context, v usecase.Viewer, id string, step usecase.ApprovalStep) (usecase.Request, error) {
	request, err := s.write(ctx, v, id, func(tx pgx.Tx) (bool, error) {
		tag, err := tx.Exec(ctx, `
			UPDATE app.requests
			SET status = $5, answer_body = COALESCE($6::text, answer_body),
				answered_at = CASE WHEN $6::text IS NULL THEN answered_at ELSE $7::timestamptz END
			WHERE tenant_id = $1 AND id = $2 AND kind = 'agent' AND status = $4
				AND $3 = CASE WHEN status IN ('awaiting_send', 'awaiting_acceptance') THEN owner_id ELSE addressee_id END`,
			v.TenantID, id, v.UserID, step.From, step.To, step.Body, v.Now)
		if err != nil || tag.RowsAffected() == 0 {
			return false, err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO app.request_approvals (tenant_id, request_id, step, user_id, created_at)
			VALUES ($1, $2, $3, $4, $5)`, v.TenantID, id, step.From, v.UserID, v.Now)
		return true, err
	}, func(tx pgx.Tx) error {
		current, err := visibleRequest(ctx, tx, v, id)
		if err != nil {
			return err
		}
		if current.Status != step.From || waitedOn(current, v.UserID) {
			return usecase.ErrRequestNotOpen
		}
		return usecase.ErrForbidden
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("approve request: %w", err)
	}
	return request, nil
}

// DeferRequest sets or clears the viewer's own deferral of an unfinished request.
func (s *Store) DeferRequest(ctx context.Context, v usecase.Viewer, id string, until *time.Time) (usecase.Request, error) {
	request, err := s.write(ctx, v, id, func(tx pgx.Tx) (bool, error) {
		// Lock the row so it cannot finish while the deferral is written.
		var found string
		err := tx.QueryRow(ctx, `
			SELECT id FROM app.requests
			WHERE tenant_id = $1 AND id = $2 AND status NOT IN ('answered', 'declined')
				AND (addressee_id IS NULL OR (addressee_id = $3 AND status <> 'awaiting_send'))
			FOR NO KEY UPDATE`, v.TenantID, id, v.UserID).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if until == nil {
			_, err = tx.Exec(ctx, "DELETE FROM app.request_deferrals WHERE tenant_id = $1 AND request_id = $2 AND user_id = $3", v.TenantID, id, v.UserID)
		} else {
			_, err = tx.Exec(ctx, `
				INSERT INTO app.request_deferrals (tenant_id, request_id, user_id, until) VALUES ($1, $2, $3, $4)
				ON CONFLICT (request_id, user_id) DO UPDATE SET until = EXCLUDED.until`, v.TenantID, id, v.UserID, *until)
		}
		return true, err
	}, func(tx pgx.Tx) error { return refusal(ctx, tx, v, id) })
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
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM app.requests
			WHERE tenant_id = $1 AND agent_id = $2 AND status NOT IN ('answered', 'declined')`,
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
		status := usecase.RequestOpen
		if in.Kind == usecase.KindAgent {
			if addressee == nil || *addressee == agent.OwnerID {
				return usecase.ErrOwnAddressee
			}
			status = usecase.RequestAwaitingSend
		}
		var id string
		err := tx.QueryRow(ctx, `
			INSERT INTO app.requests (tenant_id, agent_id, agent_name, owner_id, addressee_id, title, body, created_at, kind, status)
			SELECT tenant_id, id, name, owner_id, $4, $5, $6, $7, $8, $9 FROM app.agents
			WHERE tenant_id = $1 AND id = $2 AND owner_id = $3
			RETURNING id`,
			agent.TenantID, agent.AgentID, agent.OwnerID, addressee, in.Title, in.Body, in.CreatedAt, in.Kind, status).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return usecase.ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		request, err = oneRequest(ctx, tx, selectRequest(requesterAgentReply)+" AND r.id = $4", agent.TenantID, nil, in.CreatedAt, id)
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
		request, err = oneRequest(ctx, tx, selectRequest(requesterAgentReply)+" AND r.id = $4 AND r.agent_id = $5 AND r.owner_id = $6",
			agent.TenantID, nil, time.Time{}, id, agent.AgentID, agent.OwnerID)
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("select agent request: %w", err)
	}
	return request, nil
}

// CheckInbox reads both lists of one agent without changing anything.
func (s *Store) CheckInbox(ctx context.Context, agent usecase.AgentIdentity, repliesSince time.Time, limit int) (usecase.AgentInbox, error) {
	var inbox usecase.AgentInbox
	err := s.inTenantTx(ctx, agent.TenantID, func(tx pgx.Tx) error {
		list := func(query string, args ...any) ([]usecase.Request, error) {
			rows, err := tx.Query(ctx, query, args...)
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, scanRequest)
		}
		var err error
		inbox.Incoming, err = list(selectRequest(incomingReply)+incomingVisible+
			" AND r.status = 'open' ORDER BY r.created_at DESC, r.id DESC LIMIT $6",
			agent.TenantID, nil, time.Time{}, agent.OwnerID, agent.AgentID, limit)
		if err != nil {
			return err
		}
		inbox.Replies, err = list(selectRequest(requesterAgentReply)+`
			AND r.agent_id = $4 AND r.owner_id = $5 AND r.status IN ('answered', 'declined')
			AND `+finishedAt+` > $6 ORDER BY `+finishedAt+` DESC, r.id DESC LIMIT $7`,
			agent.TenantID, nil, time.Time{}, agent.AgentID, agent.OwnerID, repliesSince, limit)
		return err
	})
	if err != nil {
		return usecase.AgentInbox{}, fmt.Errorf("select agent inbox: %w", err)
	}
	return inbox, nil
}

// ReplyRequest is one conditional update, so of several agents only the first
// reply wins. A revoked agent cannot write.
func (s *Store) ReplyRequest(ctx context.Context, agent usecase.AgentIdentity, id, body string, now time.Time) (usecase.Request, error) {
	var request usecase.Request
	err := s.inTenantTx(ctx, agent.TenantID, func(tx pgx.Tx) error {
		const exists = "EXISTS (SELECT 1 FROM app.agents WHERE tenant_id = $1 AND id = $2 AND owner_id = $3)"
		tag, err := tx.Exec(ctx, `
			UPDATE app.requests AS r
			SET status = 'awaiting_reply', answer_body = $5, responder_id = $3, answered_at = $6, reply_agent_id = $2
			WHERE r.tenant_id = $1 AND r.id = $4 AND r.kind = 'agent' AND r.status = 'open' AND r.addressee_id = $3
				AND `+approved(usecase.RequestAwaitingReceipt)+" AND "+exists,
			agent.TenantID, agent.AgentID, agent.OwnerID, id, body, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var live bool
			if err := tx.QueryRow(ctx, "SELECT "+exists, agent.TenantID, agent.AgentID, agent.OwnerID).Scan(&live); err != nil {
				return err
			}
			if !live {
				return usecase.ErrUnauthenticated
			}
		}
		request, err = oneRequest(ctx, tx, selectRequest(incomingReply)+incomingVisible+" AND r.id = $6",
			agent.TenantID, nil, now, agent.OwnerID, agent.AgentID, id)
		if err == nil && tag.RowsAffected() == 0 {
			return usecase.ErrRequestNotOpen
		}
		return err
	})
	if err != nil {
		return usecase.Request{}, fmt.Errorf("reply to request: %w", err)
	}
	return request, nil
}
