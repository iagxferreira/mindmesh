package main

import (
	"context"
	"sync"

	"mindmesh.local/shared/client"
)

// App exposes actions, never the HTTP client or authentication secrets.
type App struct {
	mu     sync.Mutex
	ctx    context.Context
	client *client.Client
}

type Problem struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type Result struct {
	Problem *Problem `json:"problem,omitempty"`
}

func NewApp() *App                         { return &App{ctx: context.Background()} }
func (a *App) startup(ctx context.Context) { a.ctx = ctx }

func (a *App) SetServer(serverURL string) Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.client = nil
	c, err := client.New(serverURL)
	if err != nil {
		return Result{Problem: &Problem{Code: "SERVER_URL", Message: "Use an HTTPS server URL, or HTTP on localhost for development.", Fields: map[string]string{"serverURL": "Enter a server URL without credentials, query, or fragment."}}}
	}
	if err := c.Health(a.ctx); err != nil {
		return Result{Problem: &Problem{Code: "UNAVAILABLE", Message: "Cannot reach this server. Check the address and connection, then retry."}}
	}
	a.client = c
	return Result{}
}
