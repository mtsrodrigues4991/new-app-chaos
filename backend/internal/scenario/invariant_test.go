package scenario

import (
	"strings"
	"testing"
)

func invariantScenario() Scenario {
	return Scenario{
		Name:      "pix",
		Target:    Target{Container: "pix", BaseURL: "http://pix:8080"},
		Endpoints: []Endpoint{{Method: "GET", Path: "/x", Weight: 1}},
		Profile:   Profile{Type: ProfileRamp, VUs: 1, DurationSeconds: 30},
		Auth: &Auth{Users: []Credential{{Username: "maria", Password: "m"}, {Username: "joao", Password: "j"}},
			Header: "Authorization", Value: "Bearer {{token}}",
			Login: Step{Method: "POST", Path: "/login", Body: `{"usuario":"{{usuario}}","senha":"{{senha}}"}`,
				Extract: []Extract{{Name: "token", From: FromJSON, Path: "token"}}}},
		Invariants: []Invariant{{ID: "bola", Name: "joão não lê chave da maria", Kind: InvariantAccess,
			Setup: []Step{{Name: "cria", User: "maria", Method: "POST", Path: "/chaves", Body: `{"v":"{{$cpf}}"}`,
				Extract: []Extract{{Name: "id", From: FromJSON, Path: "id"}}}},
			Check: []Step{{Name: "lê", User: "joao", Method: "GET", Path: "/chaves/{{id}}",
				Asserts: []Assertion{{Source: AssertStatus, Op: OpNotEquals, Value: "2xx"}}}}}},
	}
}

func TestValidateInvariants(t *testing.T) {
	ok := invariantScenario()
	if err := ok.Validate(); err != nil {
		t.Fatalf("esperava válido: %v", err)
	}
	cases := map[string]func(s *Scenario){
		"não está na lista do login": func(s *Scenario) { s.Invariants[0].Check[0].User = "ze" },
		"pelo menos uma conferência": func(s *Scenario) { s.Invariants[0].Check[0].Asserts = nil },
		"não foi definida antes":     func(s *Scenario) { s.Invariants[0].Setup = nil },
		"categoria desconhecida":     func(s *Scenario) { s.Invariants[0].Kind = "x" },
		"menor que a duração":        func(s *Scenario) { s.Invariants[0].EverySeconds = 30 },
		"pede o login":               func(s *Scenario) { s.Auth = nil },
		"id repetido":                func(s *Scenario) { s.Invariants = append(s.Invariants, s.Invariants[0]) },
		"\"no máximo\" pede um número": func(s *Scenario) {
			s.Invariants[0].Check[0].Asserts[0] = Assertion{Source: AssertJSON, Path: "[*]", Op: OpCountMax, Value: "x"}
		},
	}
	for want, mut := range cases {
		s := invariantScenario()
		s.Invariants = append([]Invariant{}, s.Invariants...)
		inv := s.Invariants[0]
		inv.Check = append([]Step{}, inv.Check...)
		inv.Check[0].Asserts = append([]Assertion{}, inv.Check[0].Asserts...)
		s.Invariants[0] = inv
		mut(&s)
		err := s.Validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// No modo só caos o login vale só para as invariantes, e é validado.
	s := invariantScenario()
	s.Mode, s.ProbePath = ModeChaos, "/health"
	s.Faults = []Fault{{ID: "f", Type: FaultKillRestart, StartSeconds: 5, DurationSeconds: 5, Params: map[string]string{}}}
	s.Auth.Header = ""
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "cabeçalho") {
		t.Errorf("login no só caos: %v", err)
	}
}
