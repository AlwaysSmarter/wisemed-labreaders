package siuidata

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDatabaseInitializationSurvivesRequestCancellation(t *testing.T) {
	lifetime, stop := context.WithCancel(context.Background())
	defer stop()
	m := &Module{workCtx: lifetime}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	pool := &pgxpool.Pool{}
	connect := func(ctx context.Context, _ settings) (*pgxpool.Pool, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return pool, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	request, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := m.databaseWithConnector(request, connect); result <- err }()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("request: %v", err)
	}
	if lifetime.Err() != nil {
		t.Fatal("request canceled module lifetime")
	}
	ctx, end := context.WithTimeout(context.Background(), 5*time.Second)
	defer end()
	second := make(chan error, 1)
	go func() {
		got, err := m.databaseWithConnector(ctx, connect)
		if err == nil && got != pool {
			err = errors.New("wrong initialized pool")
		}
		second <- err
	}()
	close(release)
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	got, err := m.databaseWithConnector(ctx, connect)
	if err != nil || got != pool || calls.Load() != 1 {
		t.Fatalf("initialization repeated: calls=%d err=%v", calls.Load(), err)
	}
}

func TestDatabaseInitializationStopsWithModule(t *testing.T) {
	lifetime, stop := context.WithCancel(context.Background())
	defer stop()
	m := &Module{workCtx: lifetime}
	started := make(chan struct{})
	connect := func(ctx context.Context, _ settings) (*pgxpool.Pool, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := m.databaseWithConnector(ctx, connect); result <- err }()
	<-started
	stop()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown: %v", err)
	}
	if _, err := m.databaseWithConnector(ctx, connect); err == nil {
		t.Fatal("initialization restarted after shutdown")
	}
}

func TestSettingsCannotChangeDuringDatabaseInitialization(t *testing.T) {
	m := &Module{cfg: defaultSettings(), guard: fakeGuard{true, true}, dbInit: &databaseInitialization{done: make(chan struct{})}}
	response := httptest.NewRecorder()
	m.settingsHTTP(response, httptest.NewRequest(http.MethodPut, prefix+"settings", strings.NewReader(`{"postgres_database":"different"}`)))
	if response.Code != http.StatusConflict {
		t.Fatalf("settings update during migration: %d %s", response.Code, response.Body.String())
	}
	if m.cfg.PGDatabase != "" {
		t.Fatal("configuration changed during migration")
	}
}
