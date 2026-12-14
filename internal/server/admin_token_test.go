package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gymbag/internal/config"
)

// A secret file that other users can read must not be used when Gymbag can't restrict it (for example a root-owned
// 0644 file): anyone who can read it could call the Admin API or forge clearance cookies.
func TestSecretFileOthersCanReadIsRejectedWhenItCannotBeRestricted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits")
	}
	orig := chmodSecretFile
	t.Cleanup(func() { chmodSecretFile = orig })
	chmodSecretFile = func(string, fs.FileMode) error { return fs.ErrPermission }

	cfg := config.Default()
	cfg.TLS.CertDir = t.TempDir()
	tokenPath := AdminTokenPath(cfg)
	if err := os.WriteFile(tokenPath, []byte("readable-admin-token-0123456789\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tokenPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if tok, err := ResolveAdminToken(cfg, nil); err == nil {
		t.Fatalf("ResolveAdminToken used a token other users can read: %q", tok)
	}
	secretPath := filepath.Join(cfg.TLS.CertDir, "secret")
	if err := os.WriteFile(secretPath, []byte("readable-clearance-secret-0123456789\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secretPath, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSecret(cfg, nil); err == nil {
		t.Fatal("ResolveSecret used a secret other users can read")
	}

	// A file that only its owner can read is fine, and so is one Gymbag can tighten itself.
	if err := os.Chmod(tokenPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := ResolveAdminToken(cfg, nil); err != nil || tok != "readable-admin-token-0123456789" {
		t.Fatalf("ResolveAdminToken on a 0600 file = %q, %v", tok, err)
	}
	chmodSecretFile = orig
	if err := os.Chmod(secretPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSecret(cfg, nil); err != nil {
		t.Fatalf("ResolveSecret on a file it can restrict: %v", err)
	}
	if info, err := os.Stat(secretPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file not restricted to 0600: %v %v", info.Mode().Perm(), err)
	}
}

// A token file that exists but can't be read must not be silently replaced with a new token.
func TestUnreadableTokenFileIsNotReplaced(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions enforced for the current user")
	}
	cfg := config.Default()
	cfg.TLS.CertDir = t.TempDir()
	tokenPath := AdminTokenPath(cfg)
	if err := os.WriteFile(tokenPath, []byte("existing-admin-token-0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tokenPath, 0o200); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tokenPath, 0o600) })
	if _, err := ResolveAdminToken(cfg, nil); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("ResolveAdminToken on an unreadable file: err = %v, want a permission error", err)
	}
	_ = os.Chmod(tokenPath, 0o600)
	if raw, err := os.ReadFile(tokenPath); err != nil || strings.TrimSpace(string(raw)) != "existing-admin-token-0123456789" {
		t.Fatalf("token file was replaced: %q %v", raw, err)
	}
}

// Removing admin_token from a watched config must switch the Admin API to <cert_dir>/admin_token, not keep the
// removed token working.
func TestReloadWithoutAdminTokenSwitchesToTheTokenFile(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.AdminAddr = "127.0.0.1:2019"
		c.AdminToken = "explicit-admin-token-0123456789"
		c.Sites = []config.SiteConfig{protectedSite("app.example.com")}
	})
	rt := h.rt
	if got := rt.AdminToken(); got != "explicit-admin-token-0123456789" {
		t.Fatalf("initial Admin API token = %q", got)
	}
	next := rt.Snapshot()
	next.AdminToken = ""
	if err := rt.ReplaceConfig(next); err != nil {
		t.Fatalf("ReplaceConfig: %v", err)
	}
	raw, err := os.ReadFile(AdminTokenPath(next))
	if err != nil {
		t.Fatalf("expected a generated admin_token file: %v", err)
	}
	if got := rt.AdminToken(); got == "explicit-admin-token-0123456789" || got != strings.TrimSpace(string(raw)) {
		t.Fatalf("after dropping admin_token the Admin API token is %q, want the token file's %q", got, strings.TrimSpace(string(raw)))
	}

	// A reload whose token can't be loaded fails and keeps the current token. Only POSIX systems have permission
	// bits that make a token file unusable.
	t.Run("token file other users can read", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permission bits")
		}
		current := rt.AdminToken()
		orig := chmodSecretFile
		t.Cleanup(func() { chmodSecretFile = orig })
		chmodSecretFile = func(string, fs.FileMode) error { return fs.ErrPermission }
		if err := os.Chmod(AdminTokenPath(next), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := rt.ReplaceConfig(next); err == nil {
			t.Fatal("ReplaceConfig accepted a token file other users can read")
		}
		if got := rt.AdminToken(); got != current {
			t.Fatalf("a failed reload changed the Admin API token to %q", got)
		}
	})
}

// A new token must never be written into an existing empty file that other users can read: the write keeps the
// file's mode, so they could read the token the Admin API then accepts.
func TestEmptyTokenFileOthersCanReadIsNotFilled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits")
	}
	orig := chmodSecretFile
	t.Cleanup(func() { chmodSecretFile = orig })
	chmodSecretFile = func(string, fs.FileMode) error { return fs.ErrPermission }

	cfg := config.Default()
	cfg.TLS.CertDir = t.TempDir()
	tokenPath := AdminTokenPath(cfg)
	if err := os.WriteFile(tokenPath, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tokenPath, 0o666); err != nil {
		t.Fatal(err)
	}
	if tok, err := ResolveAdminToken(cfg, nil); err == nil {
		t.Fatalf("ResolveAdminToken wrote a token into a file other users can read: %q", tok)
	}
	if raw, err := os.ReadFile(tokenPath); err != nil || len(raw) != 0 {
		t.Fatalf("token bytes were written into the exposed file: %q %v", raw, err)
	}

	// An empty file Gymbag can restrict is filled and ends up private.
	chmodSecretFile = orig
	tok, err := ResolveAdminToken(cfg, nil)
	if err != nil || tok == "" {
		t.Fatalf("ResolveAdminToken on a restrictable empty file = %q, %v", tok, err)
	}
	if info, err := os.Stat(tokenPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %v (%v), want 0600", info.Mode().Perm(), err)
	}
}

// recordingConfigController is an Admin API controller whose config PUT stores the submitted config.
type recordingConfigController struct {
	*mockConsoleController
	cur config.Config
}

func (c *recordingConfigController) Snapshot() config.Config { return c.cur }
func (c *recordingConfigController) ReplaceConfig(next config.Config) error {
	c.cur = next
	return nil
}

// PUT /api/v1/config with the redacted Redis URL from GET must keep the other edits to that URL.
func TestConfigPutKeepsEditsToARedactedRedisURL(t *testing.T) {
	cur := config.Default()
	cur.RedisURL = "redis://default:hunter2@old-redis:6379/0"
	ctrl := &recordingConfigController{mockConsoleController: &mockConsoleController{}, cur: cur}
	h := NewAdminHandler(ctrl)

	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
	var got config.Config
	if err := json.Unmarshal(get.Body.Bytes(), &got); err != nil || got.RedisURL != "redis://default:***REDACTED***@old-redis:6379/0" {
		t.Fatalf("GET /api/v1/config redis_url = %q (%v)", got.RedisURL, err)
	}
	got.RedisURL = strings.Replace(got.RedisURL, "old-redis:6379/0", "new-redis:6379/1", 1)
	body, _ := json.Marshal(got)
	put := httptest.NewRecorder()
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(body))
	putReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(put, putReq)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/config = %d %s", put.Code, put.Body.String())
	}
	if ctrl.cur.RedisURL != "redis://default:hunter2@new-redis:6379/1" {
		t.Fatalf("stored redis_url = %q, want the new host with the current password", ctrl.cur.RedisURL)
	}
}

// Two reloads can both find the token file missing. The second to publish must not replace the first one's token:
// it uses the published token instead, so the token in use always matches the file the console reads.
func TestSecretFilePublishedConcurrentlyIsNotReplaced(t *testing.T) {
	cfg := config.Default()
	cfg.TLS.CertDir = t.TempDir()
	path := AdminTokenPath(cfg)
	const winner = "token-published-by-another-reload"
	t.Cleanup(func() { secretPublishHook = nil })
	secretPublishHook = func(p string) {
		secretPublishHook = nil
		if err := os.WriteFile(p, []byte(winner+"\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
	tok, err := ResolveAdminToken(cfg, nil)
	if err != nil || tok != winner {
		t.Fatalf("ResolveAdminToken = %q, %v; want the token published first", tok, err)
	}
	if raw, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(raw)) != winner {
		t.Fatalf("token file = %q (%v), want the token published first", raw, err)
	}
	entries, err := os.ReadDir(cfg.TLS.CertDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cert_dir holds %v (%v), want only the token file", entries, err)
	}

	// An empty file is still filled.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := ResolveAdminToken(cfg, nil); err != nil || len(tok) < config.MinSecretLength {
		t.Fatalf("ResolveAdminToken on an empty file = %q, %v", tok, err)
	} else if raw, _ := os.ReadFile(path); strings.TrimSpace(string(raw)) != tok {
		t.Fatalf("token file = %q, want the returned token %q", raw, tok)
	}
}

// Gymbag never generates a value shorter than 16 characters. A short file, for example the remains of a failed
// write, must not become the Admin API token or the clearance secret.
func TestShortSecretFileIsRefused(t *testing.T) {
	cfg := config.Default()
	cfg.TLS.CertDir = t.TempDir()
	if err := os.WriteFile(AdminTokenPath(cfg), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := ResolveAdminToken(cfg, nil); err == nil {
		t.Fatalf("ResolveAdminToken accepted a one-character token file: %q", tok)
	}
	if err := os.WriteFile(filepath.Join(cfg.TLS.CertDir, "secret"), []byte("fifteen-chars-x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSecret(cfg, nil); err == nil {
		t.Fatal("ResolveSecret accepted a 15-character secret file")
	}
}

// A client may re-encode the masked password ("%2A%2A%2AREDACTED...") when it edits the URL. That must still keep the
// current password, and an edit whose password can't be kept must fail instead of being dropped.
func TestConfigPutHandlesReencodedAndUnrestorableRedisURLs(t *testing.T) {
	put := func(ctrl *recordingConfigController, redisURL string) *httptest.ResponseRecorder {
		next := ctrl.cur
		next.RedisURL = redisURL
		body, _ := json.Marshal(next)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		NewAdminHandler(ctrl).ServeHTTP(rec, req)
		return rec
	}
	cur := config.Default()
	cur.RedisURL = "redis://default:hunter2@old-redis:6379/0"
	ctrl := &recordingConfigController{mockConsoleController: &mockConsoleController{}, cur: cur}
	if rec := put(ctrl, "redis://default:%2A%2A%2AREDACTED%2A%2A%2A@new-redis:6379/1"); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	if ctrl.cur.RedisURL != "redis://default:hunter2@new-redis:6379/1" {
		t.Fatalf("stored redis_url = %q, want the new host with the current password", ctrl.cur.RedisURL)
	}

	cur.RedisURL = "redis://:p%zz@old-redis"
	ctrl = &recordingConfigController{mockConsoleController: &mockConsoleController{}, cur: cur}
	if rec := put(ctrl, "redis://:***REDACTED***@new-redis"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT with an unrestorable edit = %d, want 422", rec.Code)
	}
	if ctrl.cur.RedisURL != "redis://:p%zz@old-redis" {
		t.Fatalf("a rejected PUT changed redis_url to %q", ctrl.cur.RedisURL)
	}
}
