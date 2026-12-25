package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestConsoleRejectsRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("console followed redirect to a second listener")
	}))
	defer target.Close()
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing bearer token")
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer admin.Close()
	client := consoleHTTPClientFactory(3 * time.Second)
	a := adminClientContext{baseURL: admin.URL, token: "test-token"}
	if _, err := sendConsoleCommandHTTP(t.Context(), client, a, "list"); err == nil {
		t.Fatal("redirected console command reported success")
	}
	if _, err := fetchConsoleSnapshotHTTP(t.Context(), client, a, 10); err == nil {
		t.Fatal("redirected console snapshot reported success")
	}
}
