package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerSelection(t *testing.T) {
	a := NewApp()
	if a.SetServer("http://example.com").Problem == nil {
		t.Fatal("accepted insecure server")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || r.Header.Get("Authorization") != "" {
			t.Error("unsafe health request")
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	if a.SetServer(s.URL).Problem != nil || a.client == nil {
		t.Fatal("cannot select server")
	}
	s.Close()
	if a.SetServer(s.URL).Problem == nil || a.client != nil {
		t.Fatal("retained unavailable client")
	}
}
