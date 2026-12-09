package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestConfig(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"DATABASE_URL": "x"}))
	if err != nil || c.registration || c.address != "127.0.0.1:8080" || c.registerLimit != 5 {
		t.Fatalf("unsafe defaults: %+v %v", c, err)
	}
	for _, values := range []map[string]string{
		{},
		{"DATABASE_URL": "x", "MINDMESH_REGISTRATION_ENABLED": "yes please"},
		{"DATABASE_URL": "x", "MINDMESH_REGISTER_RATE_PER_MINUTE": "0"},
		{"DATABASE_URL": "x", "MINDMESH_TRUSTED_PROXIES": "proxy.internal"},
		{"DATABASE_URL": "x", "MINDMESH_TRUSTED_PROXIES": "0.0.0.0/0"},
	} {
		if _, err := loadConfig(env(values)); err == nil {
			t.Errorf("accepted %v", values)
		}
	}
	c, err = loadConfig(env(map[string]string{"DATABASE_URL": "x", "MINDMESH_TRUSTED_PROXIES": "127.0.0.1, 10.0.0.0/8"}))
	if err != nil || len(c.trustedProxies) != 2 {
		t.Fatal(c.trustedProxies, err)
	}
	if run(context.Background(), []string{"bogus"}, env(nil)) == nil {
		t.Fatal("accepted unknown command")
	}
}

func TestShutdownDrainsInFlightRequests(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	stopped := make(chan error, 1)
	go func() {
		stopped <- serveHTTP(ctx, listener, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(started)
			<-release
			_, _ = io.WriteString(w, "done")
		}))
	}()
	body := make(chan string, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			body <- err.Error()
			return
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		body <- string(data)
	}()
	<-started
	cancel()
	select {
	case <-stopped:
		t.Fatal("stopped with a request in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := <-body; got != "done" {
		t.Fatal(got)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}
