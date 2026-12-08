package httpapi

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"mindmesh.local/shared/api"
)

const (
	maxBodyBytes = 16 << 10
	// maxAnswerBytes fits an 8,000 character answer in any script or escaping.
	maxAnswerBytes = 64 << 10
)

// decode strictly reads one JSON object. encoding/json/v2 rejects unknown,
// duplicate, and differently cased members, trailing values, and invalid UTF-8.
func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	return decodeLimit(w, r, into, maxBodyBytes)
}

func decodeLimit(w http.ResponseWriter, r *http.Request, into any, limit int64) bool {
	media, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	charset := parameters["charset"]
	if err != nil || media != "application/json" || (charset != "" && !strings.EqualFold(charset, "utf-8")) {
		writeError(w, http.StatusUnsupportedMediaType, api.CodeValidationError, "Use application/json.", nil)
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, api.CodeValidationError, "Request body is too large.", nil)
		return false
	}
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	if err != nil || len(trimmed) == 0 || trimmed[0] != '{' ||
		json.Unmarshal(body, into, json.RejectUnknownMembers(true)) != nil {
		writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", nil)
		return false
	}
	return true
}

func emptyBody(w http.ResponseWriter, r *http.Request) bool {
	var one [1]byte
	if n, err := io.ReadFull(r.Body, one[:]); n != 0 || err != io.EOF {
		writeError(w, http.StatusBadRequest, api.CodeValidationError, "Check the submitted fields.", nil)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = jsonv1.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string, fields map[string]string) {
	writeJSON(w, status, api.ErrorResponse{Error: api.ErrorDetail{Code: code, Message: message, Fields: fields}})
}
