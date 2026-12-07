package httpapi

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"mindmesh.local/api/internal/mcpapi"
	"mindmesh.local/api/internal/usecase"
	"mindmesh.local/shared/api"
)

const agentRequestsPerMinute = 120

// mcpEndpoint authenticates and bounds every MCP request before the protocol
// handler sees it.
func (s *server) mcpEndpoint() http.Handler {
	protocol := mcpapi.NewHandler(s.WhoAmI, s.Logger)
	perAgent := newLimiter(agentRequestsPerMinute, s.Now)
	endpoint := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, err := s.AuthenticateAgent.Execute(r.Context(), bearer(r))
		if errors.Is(err, usecase.ErrUnauthenticated) {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if ok, wait := perAgent.allow(identity.AgentID); !ok {
			writeRateLimited(w, wait)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mcpapi.MaxBodyBytes))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, api.CodeValidationError, "Request body is too large.", nil)
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", nil)
			return
		}
		r = r.WithContext(mcpapi.WithIdentity(r.Context(), identity))
		r.Body = io.NopCloser(bytes.NewReader(body))
		protocol.ServeHTTP(&noStoreWriter{ResponseWriter: w}, r)
	})
	// MCP requires Origin validation. Agents are not browsers, so cross-origin
	// browser requests are refused outright.
	origin := http.NewCrossOriginProtection()
	origin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, api.CodeValidationError, "Cross-origin requests are not allowed.", nil)
	}))
	return origin.Handler(endpoint)
}

// noStoreWriter restores Cache-Control: no-store, which the SDK overwrites.
type noStoreWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *noStoreWriter) WriteHeader(status int) {
	w.wrote = true
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
}

func (w *noStoreWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *noStoreWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *noStoreWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
