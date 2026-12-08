package httpapi

import (
	"net/http"
	"time"

	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/api/internal/wire"
	"mindmesh.local/shared/api"
)

func (s *server) inbox(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	requests, err := s.Inbox.Execute(r.Context(), token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := api.InboxResponse{Items: make([]api.Request, len(requests))}
	for i, request := range requests {
		list.Items[i] = wire.Request(request)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) request(w http.ResponseWriter, r *http.Request) {
	token, ok := protected(w, r)
	if !ok {
		return
	}
	s.writeRequest(w, r)(s.Respond.Get(r.Context(), token, r.PathValue("id")))
}

func (s *server) answerRequest(w http.ResponseWriter, r *http.Request) {
	var in api.AnswerRequest
	if !decodeLimit(w, r, &in, maxAnswerBytes) {
		return
	}
	s.writeRequest(w, r)(s.Respond.Answer(r.Context(), bearer(r), r.PathValue("id"), in.Body))
}

func (s *server) declineRequest(w http.ResponseWriter, r *http.Request) {
	var in api.DeclineRequest
	if !decodeLimit(w, r, &in, maxAnswerBytes) {
		return
	}
	s.writeRequest(w, r)(s.Respond.Decline(r.Context(), bearer(r), r.PathValue("id"), in.Reason))
}

func (s *server) approveRequest(w http.ResponseWriter, r *http.Request) {
	// Not api.ApproveRequest: an absent body keeps the draft, while an empty one
	// is invalid and must not approve text the person cleared.
	var in struct {
		ExpectedStatus string  `json:"expectedStatus"`
		Body           *string `json:"body"`
	}
	// An edited reply needs the same room as an answer.
	if !decodeLimit(w, r, &in, maxAnswerBytes) {
		return
	}
	s.writeRequest(w, r)(s.Respond.Approve(r.Context(), bearer(r), r.PathValue("id"), in.ExpectedStatus, in.Body))
}

func (s *server) deferRequest(w http.ResponseWriter, r *http.Request) {
	// until is required: an explicit null clears, an absent member is an error.
	var in struct {
		Until rawValue `json:"until"`
	}
	if !decode(w, r, &in) {
		return
	}
	until, ok := in.Until.time()
	if !ok {
		writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.",
			map[string]string{"until": "Use an RFC3339 time or null."})
		return
	}
	s.writeRequest(w, r)(s.Respond.Defer(r.Context(), bearer(r), r.PathValue("id"), until))
}

func (s *server) writeRequest(w http.ResponseWriter, r *http.Request) func(usecase.Request, error) {
	return func(request usecase.Request, err error) {
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, wire.Request(request))
	}
}

// rawValue keeps the JSON text of a member, distinguishing null from absent.
type rawValue string

// UnmarshalJSON records the value verbatim.
func (v *rawValue) UnmarshalJSON(data []byte) error { *v = rawValue(data); return nil }

func (v rawValue) time() (*time.Time, bool) {
	if v == "null" {
		return nil, true
	}
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		return nil, false
	}
	parsed, err := time.Parse(time.RFC3339, string(v[1:len(v)-1]))
	if err != nil {
		return nil, false
	}
	parsed = parsed.UTC()
	return &parsed, true
}
