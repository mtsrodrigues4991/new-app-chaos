package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type issuer struct {
	key   *rsa.PrivateKey
	srv   *httptest.Server
	hits  int
	oidc  *OIDC
	clock time.Time
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	is := &issuer{key: k, clock: time.Unix(1_800_000_000, 0)}
	is.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		is.hits++
		e := big.NewInt(int64(k.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(e)}}})
	}))
	t.Cleanup(is.srv.Close)
	is.oidc = &OIDC{Repos: []string{"dono/app"}, Audience: "new-app-chaos", JWKSURL: is.srv.URL, Now: func() time.Time { return is.clock }}
	return is
}

func (is *issuer) sign(t *testing.T, key *rsa.PrivateKey, hdr, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	in := enc(hdr) + "." + enc(claims)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (is *issuer) claims() map[string]any {
	now := is.clock.Unix()
	return map[string]any{"iss": GitHubIssuer, "aud": "new-app-chaos", "exp": now + 300, "nbf": now - 10, "iat": now - 10,
		"repository": "dono/app", "workflow_ref": "dono/app/.github/workflows/nac-gate.yml@refs/pull/7/merge", "run_id": "99", "actor": "mateus"}
}

var hdr = map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"}

func TestOIDCAcceptsAGitHubToken(t *testing.T) {
	is := newIssuer(t)
	ci, err := is.oidc.Verify(context.Background(), is.sign(t, is.key, hdr, is.claims()))
	if err != nil {
		t.Fatal(err)
	}
	if ci.Repository != "dono/app" || ci.RunID != "99" || ci.Name() != "ci:dono/app" {
		t.Fatalf("identidade: %+v", ci)
	}
	// As chaves ficam em cache.
	_, _ = is.oidc.Verify(context.Background(), is.sign(t, is.key, hdr, is.claims()))
	if is.hits != 1 {
		t.Fatalf("buscou as chaves %d vezes", is.hits)
	}
}

func TestOIDCRejects(t *testing.T) {
	is := newIssuer(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	with := func(k string, v any) map[string]any {
		c := is.claims()
		c[k] = v
		return c
	}
	for name, c := range map[string]struct {
		tok   string
		wants string
	}{
		"outra chave":       {is.sign(t, other, hdr, is.claims()), "assinatura"},
		"outro repositório": {is.sign(t, is.key, hdr, with("repository", "intruso/app")), "não pode chamar"},
		"outra audiência":   {is.sign(t, is.key, hdr, with("aud", "sts.amazonaws.com")), "audiência"},
		"outro emissor":     {is.sign(t, is.key, hdr, with("iss", "https://evil")), "emissor"},
		"expirado":          {is.sign(t, is.key, hdr, with("exp", is.clock.Unix()-120)), "expirado"},
		"alg none":          {is.sign(t, is.key, map[string]any{"alg": "none", "kid": "k1"}, is.claims()), "algoritmo"},
		"kid desconhecido":  {is.sign(t, is.key, map[string]any{"alg": "RS256", "kid": "k9"}, is.claims()), "desconhecida"},
		"lixo":              {"abc", "formato"},
	} {
		_, err := is.oidc.Verify(context.Background(), c.tok)
		if !errors.Is(err, ErrToken) || !strings.Contains(err.Error(), c.wants) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Audiência em lista também vale.
	if _, err := is.oidc.Verify(context.Background(), is.sign(t, is.key, hdr, with("aud", []string{"x", "new-app-chaos"}))); err != nil {
		t.Fatal(err)
	}
}

// O token do CI só abre as rotas do gate; no resto, 401 mesmo com um token válido.
func TestMiddlewareAcceptsCITokenOnlyOnGateRoutes(t *testing.T) {
	srv, s := newServer(t)
	is := newIssuer(t)
	is.oidc.Now = time.Now
	is.clock = time.Now()
	s.OIDC = is.oidc
	tok := is.sign(t, is.key, hdr, is.claims())
	call := func(method, path, token string) int {
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, c := range []struct {
		method, path, token string
		want                int
	}{
		{"POST", "/api/gates", tok, http.StatusOK},
		{"GET", "/api/gates/abc", tok, http.StatusOK},
		{"POST", "/api/gates/abc/abort", tok, http.StatusOK},
		{"GET", "/api/gates", tok, http.StatusUnauthorized}, // listar todos é coisa de pessoa
		{"GET", "/api/scenarios", tok, http.StatusUnauthorized},
		{"POST", "/api/gates", "lixo.lixo.lixo", http.StatusUnauthorized},
		{"POST", "/api/gates", "", http.StatusUnauthorized},
	} {
		if got := call(c.method, c.path, c.token); got != c.want {
			t.Errorf("%s %s: %d, esperado %d", c.method, c.path, got, c.want)
		}
	}
}
