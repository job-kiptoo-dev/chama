package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"

	"chama/pkg/config"
	"chama/pkg/store"
)

const healthBody = `{"ok":true}`

// StoreFactory opens a Backend for a database URL. Errors must not include
// the URL.
type StoreFactory func(ctx context.Context, databaseURL string) (store.Backend, error)

// PostgresStore is the production StoreFactory.
func PostgresStore(ctx context.Context, databaseURL string) (store.Backend, error) {
	return store.NewPostgres(ctx, databaseURL)
}

// Deps lazily builds configuration, the store and the handlers on first use,
// once per process, so the server starts (and /api/health answers) without
// any env vars: the callbacks never need APP_API_TOKEN, and the read API
// never needs the callback settings. If init fails the failure is cached and
// every request gets a generic 500.
type Deps struct {
	lookup   config.Lookup
	newStore StoreFactory
	log      *slog.Logger

	storeOnce sync.Once
	storeURL  string
	st        store.Backend
	storeErr  error

	cbOnce sync.Once
	cb     *Callbacks
	cbErr  error

	readOnce sync.Once
	read     *Read
	registry *Registry
	readErr  error
}

// NewDeps returns lazily initialised dependencies. lookup reads env vars and
// newStore opens the store. A nil logger uses slog.Default().
func NewDeps(lookup config.Lookup, newStore StoreFactory, logger *slog.Logger) *Deps {
	if logger == nil {
		logger = slog.Default()
	}
	return &Deps{lookup: lookup, newStore: newStore, log: logger}
}

var defaultDeps = NewDeps(os.Getenv, PostgresStore, nil)

// Default returns the process-wide Deps that read the real environment and
// use Postgres. The root server and the dev server use it.
func Default() *Deps {
	return defaultDeps
}

// Confirm serves the C2B confirmation callback.
func (d *Deps) Confirm(w http.ResponseWriter, r *http.Request) {
	cb, ok := d.callbacks(w)
	if !ok {
		return
	}
	cb.Confirm(w, r)
}

// Validate serves the C2B validation callback.
func (d *Deps) Validate(w http.ResponseWriter, r *http.Request) {
	cb, ok := d.callbacks(w)
	if !ok {
		return
	}
	cb.Validate(w, r)
}

// Payments serves GET /api/payments.
func (d *Deps) Payments(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.read.Payments(w, r)
	}
}

// Chama serves GET /api/chama.
func (d *Deps) Chama(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.Chama(w, r)
	}
}

// PutChama serves PUT /api/chama.
func (d *Deps) PutChama(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.PutChama(w, r)
	}
}

// Members serves GET /api/members.
func (d *Deps) Members(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.Members(w, r)
	}
}

// CreateMember serves POST /api/members.
func (d *Deps) CreateMember(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.CreateMember(w, r)
	}
}

// UpdateMember serves PATCH /api/members/{id}.
func (d *Deps) UpdateMember(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.UpdateMember(w, r)
	}
}

// SetLink serves PUT /api/payments/{trans_id}/link.
func (d *Deps) SetLink(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.SetLink(w, r)
	}
}

// ClearLink serves DELETE /api/payments/{trans_id}/link.
func (d *Deps) ClearLink(w http.ResponseWriter, r *http.Request) {
	if d.initRead(w) {
		d.registry.ClearLink(w, r)
	}
}

// initRead builds the read and registry APIs once. Both use the read config
// (APP_API_TOKEN) and the shared store. On failure it writes the generic
// 500 and reports false.
func (d *Deps) initRead(w http.ResponseWriter) bool {
	d.readOnce.Do(func() {
		cfg, err := config.LoadRead(d.lookup)
		if err != nil {
			d.readErr = err
			return
		}
		st, err := d.store(cfg.DatabaseURL)
		if err != nil {
			d.readErr = err
			return
		}
		d.read = NewRead(st, st, cfg.AppAPIToken, nil, d.log)
		d.registry = NewRegistry(st, cfg.AppAPIToken, cfg.ChamaShortcode, nil, d.log)
	})
	if d.readErr != nil {
		d.logInitError("read api", d.readErr)
		writeJSON(w, d.log, http.StatusInternalServerError, readInternalBody)
		return false
	}
	return true
}

func (d *Deps) callbacks(w http.ResponseWriter) (*Callbacks, bool) {
	d.cbOnce.Do(func() {
		cfg, err := config.LoadCallbacks(d.lookup)
		if err != nil {
			d.cbErr = err
			return
		}
		st, err := d.store(cfg.DatabaseURL)
		if err != nil {
			d.cbErr = err
			return
		}
		d.cb = NewCallbacks(st, cfg.CallbackPathToken, cfg.AllowedShortcodes, d.log)
	})
	if d.cbErr != nil {
		d.logInitError("callbacks", d.cbErr)
		writeJSON(w, d.log, http.StatusInternalServerError, internalErrorBody)
		return nil, false
	}
	return d.cb, true
}

// store opens the shared store once. Both handler groups read the same
// DATABASE_URL, so one store serves both; the callbacks only see it as a
// store.Store.
func (d *Deps) store(databaseURL string) (store.Backend, error) {
	d.storeOnce.Do(func() {
		d.storeURL = databaseURL
		if d.newStore == nil {
			d.storeErr = errors.New("httpapi: no store factory configured")
			return
		}
		d.st, d.storeErr = d.newStore(context.Background(), databaseURL)
	})
	if d.storeErr == nil && d.storeURL != databaseURL {
		return nil, errors.New("httpapi: DATABASE_URL changed after store init")
	}
	return d.st, d.storeErr
}

// logInitError logs an init failure. Config errors are logged by variable
// name only; store errors are already sanitised by the factory.
func (d *Deps) logInitError(component string, err error) {
	var cfgErr *config.Error
	if errors.As(err, &cfgErr) {
		d.log.Error(component+" init failed: invalid config", "vars", cfgErr.Vars())
		return
	}
	d.log.Error(component+" init failed", "error", err.Error())
}

// Health reports liveness without touching the database.
func Health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set(headerAllow, "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set(headerContentType, contentTypeJSON)
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.WriteString(w, healthBody); err != nil {
		slog.Default().Debug("write response failed", "error", err.Error())
	}
}
