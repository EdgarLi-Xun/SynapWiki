// 本文件测试数据库运行时状态机。
package runtime

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/riverqueue/river"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/db"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	return config.Config{
		DataDir:           t.TempDir(),
		JWTSecret:         "0123456789abcdef0123456789abcdef",
		EncryptionKey:     make([]byte, 32),
		DatabaseSource:    config.SourceNone,
		MigrateOnStart:    false,
		WorkerConcurrency: 2,
	}
}

type testJobArgs struct{}

func (testJobArgs) Kind() string { return "test_job" }

type testJobWorker struct {
	river.WorkerDefaults[testJobArgs]
}

func (*testJobWorker) Work(context.Context, *river.Job[testJobArgs]) error { return nil }

// TestNewWorkersRegistersProvidedWorkers 验证 New Workers Registers Provided Workers。
func TestNewWorkersRegistersProvidedWorkers(t *testing.T) {
	workers, err := newWorkers(func(w *river.Workers) error {
		return river.AddWorkerSafely(w, &testJobWorker{})
	})
	if err != nil {
		t.Fatalf("newWorkers: %v", err)
	}
	if workers == nil {
		t.Fatal("expected workers bundle")
	}
}

// TestSetupTokenRequiredWhenUnconfigured 验证 Setup Token Required When Unconfigured。
func TestSetupTokenRequiredWhenUnconfigured(t *testing.T) {
	rt := New(testConfig(t))
	if rt.SetupToken() == "" || !rt.SetupTokenRequired() {
		t.Fatal("expected setup token in bootstrap mode")
	}
	if err := rt.CheckSetupToken("wrong"); err != ErrInvalidSetupToken {
		t.Fatalf("wrong token: %v", err)
	}
	if err := rt.CheckSetupToken(rt.SetupToken()); err != nil {
		t.Fatalf("valid token: %v", err)
	}
}

// TestSaveAndActivateLocksAfterReady 验证 Save And Activate Locks After Ready。
func TestSaveAndActivateLocksAfterReady(t *testing.T) {
	rt := New(testConfig(t))
	rt.SetProbe(func(ctx context.Context, databaseURL string) (db.ProbeResult, error) {
		return db.ProbeResult{OK: true, SchemaState: "empty"}, nil
	})
	rt.activateFn = func(ctx context.Context, databaseURL string) error {
		rt.mu.Lock()
		rt.state = StateReady
		rt.mu.Unlock()
		return nil
	}

	if err := rt.SaveAndActivate(context.Background(), rt.SetupToken(), "postgres://example"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if rt.State() != StateReady {
		t.Fatalf("state = %s", rt.State())
	}
	if err := rt.SaveAndActivate(context.Background(), "anything", "postgres://example"); err != ErrAlreadyConfigured {
		t.Fatalf("second save: %v", err)
	}
	if _, err := rt.TestDatabase(context.Background(), "anything", "postgres://example"); err != ErrAlreadyConfigured && err != ErrInvalidSetupToken {
		t.Fatalf("test after ready: %v", err)
	}
}

// TestConcurrentSaveRejected 验证 Concurrent Save Rejected。
func TestConcurrentSaveRejected(t *testing.T) {
	rt := New(testConfig(t))
	started := make(chan struct{})
	release := make(chan struct{})
	rt.SetProbe(func(ctx context.Context, databaseURL string) (db.ProbeResult, error) {
		close(started)
		<-release
		return db.ProbeResult{OK: true, SchemaState: "empty"}, nil
	})
	rt.activateFn = func(ctx context.Context, databaseURL string) error {
		rt.mu.Lock()
		rt.state = StateReady
		rt.mu.Unlock()
		return nil
	}

	firstErr := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		firstErr <- rt.SaveAndActivate(context.Background(), rt.SetupToken(), "postgres://example")
	}()
	<-started
	if err := rt.SaveAndActivate(context.Background(), rt.SetupToken(), "postgres://example"); err != ErrSaveInProgress {
		t.Fatalf("concurrent save: %v", err)
	}
	close(release)
	wg.Wait()
	if err := <-firstErr; err != nil {
		t.Fatalf("first save: %v", err)
	}
}

// TestSaveAndActivateFailureDoesNotPersistConfig 验证 Save And Activate Failure Does Not Persist Config。
func TestSaveAndActivateFailureDoesNotPersistConfig(t *testing.T) {
	cfg := testConfig(t)
	rt := New(cfg)
	rt.SetProbe(func(ctx context.Context, databaseURL string) (db.ProbeResult, error) {
		return db.ProbeResult{OK: false, CanCreateExtension: true, SchemaState: "empty"}, nil
	})
	rt.activateFn = func(ctx context.Context, databaseURL string) error {
		return errors.New("migrate failed")
	}

	if err := rt.SaveAndActivate(context.Background(), rt.SetupToken(), "postgres://example"); err == nil {
		t.Fatal("expected activate failure")
	}
	if rt.State() != StateUnconfigured {
		t.Fatalf("state = %s, want unconfigured", rt.State())
	}
	if rt.DatabaseSource() != config.SourceNone || !rt.SetupTokenRequired() {
		t.Fatalf("source = %s tokenRequired = %v", rt.DatabaseSource(), rt.SetupTokenRequired())
	}
	if _, err := os.Stat(cfg.ConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("config.json must not exist after failed activation, err=%v", err)
	}
}
