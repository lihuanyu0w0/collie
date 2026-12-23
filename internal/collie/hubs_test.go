package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/lihuanyu0w0/collie/web"
)

func TestRegisterHubSubpathSelfCheckAndDedup(t *testing.T) {
	t.Parallel()

	newTestServer := func(t *testing.T, publicURLs []string) (*Server, http.Handler, string) {
		t.Helper()
		dir := t.TempDir()
		auths := newAuth(nil, "master-secret-token")
		code, _ := auths.newCode("browser")
		_, browserTok, err := auths.redeem(code, "browser", "hub-peer", "")
		if err != nil {
			t.Fatalf("redeem browser token: %v", err)
		}
		srv := &Server{
			token:      "master-secret-token",
			home:       dir,
			dataDir:    dir,
			auths:      auths,
			web:        web.FS,
			publicURLs: publicURLs,
		}
		return srv, srv.Routes(), browserTok
	}

	doReg := func(h http.Handler, tok, host, prefix, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/hubs/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Host = host
		if prefix != "" {
			req.Header.Set("X-Forwarded-Prefix", prefix)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("x-forwarded-prefix distinguishes sibling subpaths and blocks self", func(t *testing.T) {
		t.Parallel()
		srv, h, tok := newTestServer(t, nil)

		// Same host + same subpath must be rejected (with or without trailing slash, or multi-hop prefix list).
		for _, tc := range []struct {
			name   string
			prefix string
			url    string
		}{
			{"exact subpath self", "/hub-b", "https://gw.example.com/hub-b"},
			{"trailing slash self", "/hub-b/", "https://gw.example.com/hub-b/"},
			{"comma separated prefix self", "/hub-b, /hub-b", "https://gw.example.com/hub-b"},
		} {
			rec := doReg(h, tok, "gw.example.com", tc.prefix, `{"name":"self","url":"`+tc.url+`","token":"t-self"}`)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
			}
		}

		// Same host + sibling subpath succeeds.
		recA := doReg(h, tok, "gw.example.com", "/hub-b", `{"name":"Hub A","url":"https://gw.example.com/hub-a/","token":"tok-a-1"}`)
		if recA.Code != http.StatusOK {
			t.Fatalf("register sibling subpath = %d: %s", recA.Code, recA.Body.String())
		}
		var respA struct {
			OK      bool `json:"ok"`
			Existed bool `json:"existed"`
			Hub     struct {
				Key string `json:"key"`
				URL string `json:"url"`
			} `json:"hub"`
		}
		if err := json.Unmarshal(recA.Body.Bytes(), &respA); err != nil || !respA.OK || respA.Existed || respA.Hub.URL != "https://gw.example.com/hub-a" {
			t.Fatalf("unexpected sibling response: %s", recA.Body.String())
		}

		// Same host + root hub succeeds when current hub lives under /hub-b.
		recRoot := doReg(h, tok, "gw.example.com", "/hub-b", `{"name":"Root Hub","url":"https://gw.example.com","token":"tok-root"}`)
		if recRoot.Code != http.StatusOK {
			t.Fatalf("register same-host root hub = %d: %s", recRoot.Code, recRoot.Body.String())
		}

		// Re-registering sibling subpath with uppercase host/scheme & trailing slash updates in place (dedup by subpath).
		recUp := doReg(h, tok, "gw.example.com", "/hub-b", `{"name":"Hub A v2","url":"HTTPS://GW.EXAMPLE.COM/hub-a","token":"tok-a-2"}`)
		if recUp.Code != http.StatusOK {
			t.Fatalf("upsert sibling subpath = %d: %s", recUp.Code, recUp.Body.String())
		}
		var respUp struct {
			OK      bool `json:"ok"`
			Existed bool `json:"existed"`
			Hub     struct {
				Key  string `json:"key"`
				Name string `json:"name"`
			} `json:"hub"`
		}
		if err := json.Unmarshal(recUp.Body.Bytes(), &respUp); err != nil || !respUp.OK || !respUp.Existed || respUp.Hub.Key != respA.Hub.Key || respUp.Hub.Name != "Hub A v2" {
			t.Fatalf("unexpected upsert response: %s", recUp.Body.String())
		}

		saved := loadHubs(srv.hubsPath())
		if len(saved) != 2 {
			t.Fatalf("expected 2 distinct hubs (/hub-a and root), got %d: %+v", len(saved), saved)
		}
		if saved[0].Key != respA.Hub.Key || saved[0].Token != "tok-a-2" || saved[1].URL != "https://gw.example.com" {
			t.Fatalf("unexpected saved hubs after subpath upsert: %+v", saved)
		}
	})

	t.Run("publicURLs subpath blocks self even without forwarded prefix and allows siblings", func(t *testing.T) {
		t.Parallel()
		_, h, tok := newTestServer(t, []string{"https://gw.example.com/hub-b"})

		// Self rejected whether proxy forwards original Host or internal loopback Host.
		for _, host := range []string{"gw.example.com", "127.0.0.1:7788"} {
			rec := doReg(h, tok, host, "", `{"name":"self","url":"https://gw.example.com/hub-b","token":"t-self"}`)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("publicURLs self (host=%s): status = %d, want 400 (body=%s)", host, rec.Code, rec.Body.String())
			}
		}

		// Sibling subpath & same-host root allowed.
		if rec := doReg(h, tok, "gw.example.com", "", `{"name":"Hub A","url":"https://gw.example.com/hub-a","token":"tok-a"}`); rec.Code != http.StatusOK {
			t.Fatalf("publicURLs sibling subpath = %d: %s", rec.Code, rec.Body.String())
		}
		if rec := doReg(h, tok, "gw.example.com", "", `{"name":"Root","url":"https://gw.example.com","token":"tok-root"}`); rec.Code != http.StatusOK {
			t.Fatalf("publicURLs same-host root = %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("root hub rejects root self and allows subpath sibling", func(t *testing.T) {
		t.Parallel()
		_, h, tok := newTestServer(t, nil)

		if rec := doReg(h, tok, "hub-b.example.com", "", `{"name":"self","url":"https://hub-b.example.com/","token":"t-self"}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("root hub self = %d, want 400", rec.Code)
		}
		if rec := doReg(h, tok, "hub-b.example.com", "", `{"name":"sub","url":"https://hub-b.example.com/hub-a","token":"tok-a"}`); rec.Code != http.StatusOK {
			t.Fatalf("root hub sibling subpath = %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("isSelfHubURL honors mounted request path prefix", func(t *testing.T) {
		t.Parallel()
		srv := &Server{}
		req := httptest.NewRequest(http.MethodPost, "/hub-b/api/hubs/register", nil)
		req.Host = "gw.example.com"
		uSelf, _ := url.Parse("https://gw.example.com/hub-b")
		uPeer, _ := url.Parse("https://gw.example.com/hub-a")
		if !srv.isSelfHubURL(req, uSelf) {
			t.Fatal("expected mounted /hub-b self URL to be detected as self")
		}
		if srv.isSelfHubURL(req, uPeer) {
			t.Fatal("expected sibling /hub-a URL not to be detected as self")
		}
	})
}
