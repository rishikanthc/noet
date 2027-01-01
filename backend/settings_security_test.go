package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSettingsEndpointNeverExposesJWTSecretOrUnauthAPIKeys(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	app, err := NewApp(dbPath)
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.DB.Close()

	now := time.Now()
	for k, v := range map[string]string{
		"siteTitle":      "Public Blog",
		"openai_api_key": "sk-secret-key-value",
	} {
		if _, err := app.DB.Exec(`INSERT OR REPLACE INTO settings (key, value, updated_at) VALUES (?, ?, ?)`, k, v, now); err != nil {
			t.Fatalf("seed setting %s: %v", k, err)
		}
	}

	// 1. Anonymous GET /api/settings returns public settings only (no jwt_secret, no openai_api_key).
	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	rec := httptest.NewRecorder()
	app.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("anon GET /api/settings status = %d, want 200", rec.Code)
	}
	var anonMap map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &anonMap); err != nil {
		t.Fatalf("decode anon settings: %v", err)
	}
	if anonMap["siteTitle"] != "Public Blog" {
		t.Fatalf("expected siteTitle=Public Blog, got %q", anonMap["siteTitle"])
	}
	if _, ok := anonMap["jwt_secret"]; ok {
		t.Fatalf("anonymous GET /api/settings leaked jwt_secret")
	}
	if _, ok := anonMap["openai_api_key"]; ok {
		t.Fatalf("anonymous GET /api/settings leaked openai_api_key")
	}

	// 2. Anonymous key queries for sensitive keys must return 403.
	for _, sensitiveKey := range []string{"jwt_secret", "openai_api_key"} {
		kReq := httptest.NewRequest(http.MethodGet, "/api/settings?key="+sensitiveKey, nil)
		kRec := httptest.NewRecorder()
		app.Mux.ServeHTTP(kRec, kReq)
		if kRec.Code != http.StatusForbidden {
			t.Fatalf("anon GET /api/settings?key=%s status = %d, want 403", sensitiveKey, kRec.Code)
		}
	}

	// 3. Authenticated editor sees openai_api_key but STILL cannot read or overwrite jwt_secret.
	tok, err := app.generateJWT(&User{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("generateJWT: %v", err)
	}
	aReq := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	aReq.Header.Set("Authorization", "Bearer "+tok)
	aRec := httptest.NewRecorder()
	app.Mux.ServeHTTP(aRec, aReq)
	if aRec.Code != http.StatusOK {
		t.Fatalf("authed GET /api/settings status = %d, want 200", aRec.Code)
	}
	var authedMap map[string]string
	if err := json.Unmarshal(aRec.Body.Bytes(), &authedMap); err != nil {
		t.Fatalf("decode authed settings: %v", err)
	}
	if authedMap["openai_api_key"] != "sk-secret-key-value" {
		t.Fatalf("authed editor should still read openai_api_key")
	}
	if _, ok := authedMap["jwt_secret"]; ok {
		t.Fatalf("authenticated GET /api/settings leaked jwt_secret")
	}

	putReq := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"key":"jwt_secret","value":"evil"}`))
	putReq.Header.Set("Authorization", "Bearer "+tok)
	putRec := httptest.NewRecorder()
	app.Mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusForbidden {
		t.Fatalf("PUT /api/settings key=jwt_secret status = %d, want 403", putRec.Code)
	}
}
