package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// O gate de release é chamado pelo CI de outro repositório. Em vez de um segredo compartilhado,
// o job do GitHub Actions pede um token OIDC (permissão id-token: write) com a audiência do app,
// e o app confere a assinatura com as chaves públicas do GitHub e o repositório que pediu. Nenhum
// segredo novo: o token vale minutos e diz de qual repositório e workflow veio.

// GitHubIssuer é o emissor dos tokens OIDC do GitHub Actions.
const GitHubIssuer = "https://token.actions.githubusercontent.com"

// DefaultAudience é a audiência pedida pelo CLI `nac gate`.
const DefaultAudience = "new-app-chaos"

// CI é a identidade de um job de CI que chamou o app.
type CI struct {
	Repository string `json:"repository"` // dono/repo
	Workflow   string `json:"workflow"`   // ex.: dono/repo/.github/workflows/nac-gate.yml@refs/pull/7/merge
	RunID      string `json:"runId"`
	Actor      string `json:"actor"`
}

// Name é como a identidade aparece no histórico.
func (c CI) Name() string { return "ci:" + c.Repository }

// OIDC confere tokens do GitHub Actions.
type OIDC struct {
	// Repos são os repositórios (dono/repo, sem diferença de maiúsculas) que podem chamar o gate.
	Repos    []string
	Audience string
	Issuer   string
	// JWKSURL é onde ficam as chaves públicas (padrão: a do emissor do GitHub).
	JWKSURL string
	Client  *http.Client
	Now     func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

// OIDCFromEnv lê GATE_OIDC_REPOS (lista separada por vírgula) e GATE_OIDC_AUDIENCE. Sem
// repositórios, nil: o CI só entra com usuário e senha.
func OIDCFromEnv() *OIDC {
	var repos []string
	for _, r := range strings.Split(os.Getenv("GATE_OIDC_REPOS"), ",") {
		if r = strings.TrimSpace(r); r != "" {
			repos = append(repos, r)
		}
	}
	if len(repos) == 0 {
		return nil
	}
	aud := strings.TrimSpace(os.Getenv("GATE_OIDC_AUDIENCE"))
	if aud == "" {
		aud = DefaultAudience
	}
	return &OIDC{Repos: repos, Audience: aud}
}

func (o *OIDC) issuer() string {
	if o.Issuer != "" {
		return o.Issuer
	}
	return GitHubIssuer
}

func (o *OIDC) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// keyFor devolve a chave pública pelo kid, buscando de novo as chaves (no máximo a cada minuto)
// quando o kid é desconhecido: o GitHub troca as chaves de tempos em tempos.
func (o *OIDC) keyFor(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if k, ok := o.keys[kid]; ok && o.now().Sub(o.fetched) < 24*time.Hour {
		return k, nil
	}
	if o.now().Sub(o.fetched) < time.Minute && o.keys != nil {
		return nil, fmt.Errorf("chave %q desconhecida", kid)
	}
	u := o.JWKSURL
	if u == "" {
		u = o.issuer() + "/.well-known/jwks"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	c := o.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("buscando as chaves do GitHub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("buscando as chaves do GitHub: HTTP %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, fmt.Errorf("chaves do GitHub: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	o.keys, o.fetched = keys, o.now()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("chave %q desconhecida", kid)
}

// ErrToken indica um token recusado (o erro diz por quê).
var ErrToken = errors.New("token do CI recusado")

func tokenErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrToken, fmt.Sprintf(format, a...))
}

// Verify confere o token: assinatura RS256 com a chave do GitHub, emissor, audiência, validade e
// repositório permitido.
func (o *OIDC) Verify(ctx context.Context, token string) (CI, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return CI{}, tokenErr("formato inválido")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodePart(parts[0], &hdr); err != nil {
		return CI{}, tokenErr("cabeçalho: %v", err)
	}
	if hdr.Alg != "RS256" {
		return CI{}, tokenErr("algoritmo %q não aceito", hdr.Alg)
	}
	key, err := o.keyFor(ctx, hdr.Kid)
	if err != nil {
		return CI{}, tokenErr("%v", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return CI{}, tokenErr("assinatura: %v", err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return CI{}, tokenErr("assinatura não confere")
	}
	var cl struct {
		Iss        string          `json:"iss"`
		Aud        json.RawMessage `json:"aud"`
		Exp        int64           `json:"exp"`
		Nbf        int64           `json:"nbf"`
		Repository string          `json:"repository"`
		Workflow   string          `json:"workflow_ref"`
		RunID      string          `json:"run_id"`
		Actor      string          `json:"actor"`
	}
	if err := decodePart(parts[1], &cl); err != nil {
		return CI{}, tokenErr("conteúdo: %v", err)
	}
	now := o.now().Unix()
	const skew = 60
	switch {
	case cl.Iss != o.issuer():
		return CI{}, tokenErr("emissor %q", cl.Iss)
	case !hasAudience(cl.Aud, o.Audience):
		return CI{}, tokenErr("audiência errada (o job deve pedir %q)", o.Audience)
	case cl.Exp == 0 || now > cl.Exp+skew:
		return CI{}, tokenErr("expirado")
	case cl.Nbf != 0 && now+skew < cl.Nbf:
		return CI{}, tokenErr("ainda não vale")
	}
	allowed := false
	for _, r := range o.Repos {
		if strings.EqualFold(r, cl.Repository) {
			allowed = true
		}
	}
	if !allowed {
		return CI{}, tokenErr("o repositório %q não pode chamar o gate (GATE_OIDC_REPOS)", cl.Repository)
	}
	return CI{Repository: cl.Repository, Workflow: cl.Workflow, RunID: cl.RunID, Actor: cl.Actor}, nil
}

func decodePart(p string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func hasAudience(raw json.RawMessage, want string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == want
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, a := range many {
			if a == want {
				return true
			}
		}
	}
	return false
}

type ciKey struct{}

// CIFrom devolve a identidade do CI que fez a requisição (false = foi uma pessoa, ou login desligado).
func CIFrom(ctx context.Context) (CI, bool) {
	c, ok := ctx.Value(ciKey{}).(CI)
	return c, ok
}

// WithCI marca o contexto com a identidade do CI (usado nos testes da API).
func WithCI(ctx context.Context, c CI) context.Context { return context.WithValue(ctx, ciKey{}, c) }

// ciPath diz se a rota aceita o token do CI: só pedir, acompanhar e abortar um gate.
func ciPath(method, path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/gates")
	if !ok {
		return false
	}
	switch {
	case rest == "" || rest == "/":
		return method == http.MethodPost
	case strings.Count(rest, "/") == 1:
		return method == http.MethodGet
	case strings.HasSuffix(rest, "/abort") && strings.Count(rest, "/") == 2:
		return method == http.MethodPost
	}
	return false
}
