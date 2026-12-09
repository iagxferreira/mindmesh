// Command mindmesh-api serves the Mindmesh API and migrates its database.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"mindmesh.local/api/internal/httpapi"
	"mindmesh.local/api/internal/postgres"
	"mindmesh.local/api/internal/security"
	"mindmesh.local/api/internal/usecase"
)

const (
	defaultAddress  = "127.0.0.1:8080"
	shutdownTimeout = 15 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "mindmesh-api:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, env func(string) string) error {
	command := "serve"
	if len(args) == 1 {
		command = args[0]
	} else if len(args) > 1 {
		command = ""
	}
	switch command {
	case "serve":
		return serve(ctx, env)
	case "migrate":
		return migrate(ctx, env)
	case "healthcheck":
		return healthcheck(ctx, env)
	}
	return errors.New("usage: mindmesh-api [serve|migrate|healthcheck]")
}

func migrate(ctx context.Context, env func(string) string) error {
	url, password := env("MIGRATION_DATABASE_URL"), env("MINDMESH_RUNTIME_PASSWORD")
	if url == "" || password == "" {
		return errors.New("MIGRATION_DATABASE_URL and MINDMESH_RUNTIME_PASSWORD are required")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return postgres.Migrate(ctx, url, password)
}

type config struct {
	databaseURL, address string
	registration         bool
	registerLimit        int
	loginLimit           int
	trustedProxies       []netip.Prefix
}

func loadConfig(env func(string) string) (config, error) {
	c := config{databaseURL: env("DATABASE_URL"), address: env("MINDMESH_LISTEN_ADDR")}
	if c.databaseURL == "" {
		return c, errors.New("DATABASE_URL is required")
	}
	if c.address == "" {
		c.address = defaultAddress
	}
	var err error
	if value := env("MINDMESH_REGISTRATION_ENABLED"); value != "" {
		if c.registration, err = strconv.ParseBool(value); err != nil {
			return c, errors.New("MINDMESH_REGISTRATION_ENABLED must be true or false")
		}
	}
	if c.registerLimit, err = positive(env, "MINDMESH_REGISTER_RATE_PER_MINUTE", 5); err != nil {
		return c, err
	}
	if c.loginLimit, err = positive(env, "MINDMESH_LOGIN_RATE_PER_MINUTE", 10); err != nil {
		return c, err
	}
	if c.trustedProxies, err = httpapi.ParseTrustedProxies(env("MINDMESH_TRUSTED_PROXIES")); err != nil {
		return c, fmt.Errorf("MINDMESH_TRUSTED_PROXIES: %w", err)
	}
	return c, nil
}

func positive(env func(string) string, name string, fallback int) (int, error) {
	value := env(name)
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return n, nil
}

func serve(ctx context.Context, env func(string) string) error {
	c, err := loadConfig(env)
	if err != nil {
		return err
	}
	store, err := postgres.Open(ctx, c.databaseURL)
	if err != nil {
		return err
	}
	defer store.Close()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	passwords := security.NewArgon2id(4)
	tokens := security.Tokens{}
	login, err := usecase.NewLogin(ctx, store, passwords, tokens, time.Now)
	if err != nil {
		return fmt.Errorf("prepare login: %w", err)
	}
	session := &usecase.GetSession{Sessions: store, Tokens: tokens, Now: time.Now}
	agentTokens := security.AgentTokens{}
	handler := httpapi.New(httpapi.Config{
		Register: &usecase.RegisterTenant{
			Enabled: c.registration, Tenants: store, Passwords: passwords, Tokens: tokens, Now: time.Now,
		},
		Login:   login,
		Session: session,
		Logout:  &usecase.Logout{Sessions: store, Tokens: tokens},
		Inbox:   &usecase.ListFastTrackRequests{Sessions: session, Requests: store, Now: time.Now},
		Respond: &usecase.RespondToRequest{Sessions: session, Requests: store, Now: time.Now},
		Agents: httpapi.Agents{
			Create: &usecase.CreateAgent{Sessions: session, Agents: store, Tokens: agentTokens, Now: time.Now},
			List:   &usecase.ListAgents{Sessions: session, Agents: store},
			Rotate: &usecase.RotateAgentCredential{Sessions: session, Agents: store, Tokens: agentTokens, Now: time.Now},
			Revoke: &usecase.RevokeAgent{Sessions: session, Agents: store},
		},
		Members: &usecase.Members{Sessions: session, Store: store, Passwords: passwords, Codes: security.InviteCodes{}, Now: time.Now},
		Join: &usecase.Join{
			Invitations: store, Codes: security.InviteCodes{}, Passwords: passwords, Tokens: tokens, Now: time.Now,
		},
		Password: &usecase.ChangePassword{Sessions: session, Store: store, Passwords: passwords},
		AuthenticateAgent: &usecase.AuthenticateAgent{
			Agents: store, Tokens: agentTokens, Throttle: httpapi.NewAgentThrottle(time.Now), Now: time.Now,
		},
		WhoAmI:         &usecase.WhoAmI{Profiles: store},
		AgentRequests:  &usecase.AgentRequests{Requests: store, Now: time.Now},
		Ready:          store.Ready,
		TrustedProxies: c.trustedProxies,
		RegisterLimit:  c.registerLimit,
		LoginLimit:     c.loginLimit,
		Now:            time.Now,
		Logger:         logger,
	})
	listener, err := net.Listen("tcp", c.address)
	if err != nil {
		return err
	}
	logger.Info("listening", "address", listener.Addr().String(), "registration", c.registration)
	return serveHTTP(ctx, listener, handler)
}

// serveHTTP serves until ctx ends, then drains in-flight requests.
func serveHTTP(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	drain, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return server.Shutdown(drain)
}

func healthcheck(ctx context.Context, env func(string) string) error {
	address := env("MINDMESH_LISTEN_ADDR")
	if address == "" {
		address = defaultAddress
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("invalid MINDMESH_LISTEN_ADDR")
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("not ready")
	}
	return nil
}
