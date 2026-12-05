// Package oracle transforma uma suspeita em experimento executável e decide, sem IA, se o
// sintoma previsto apareceu.
//
// Um Plan é aplicado sobre um cenário base (o alvo, a URL, o login e as jornadas continuam os
// dele) e diz o que muda para provocar o sintoma: o perfil de carga, as requisições, as falhas
// e as conferências. Os Criteria descrevem o sintoma em números ("p95 durante a falha acima de
// 2000 ms", "conferências reprovadas acima de 0"): uma execução reproduz a suspeita quando todos
// os critérios valem nela. A decisão sobre várias execuções está em Decide.
package oracle

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// Plan é o experimento de uma suspeita, aplicado sobre um cenário base.
type Plan struct {
	// Mode é o que roda (load, chaos ou both); vazio = o do cenário base.
	Mode scenario.Mode `json:"mode,omitempty"`
	// Profile substitui o perfil de carga do cenário base; nulo = o do cenário.
	Profile *scenario.Profile `json:"profile,omitempty"`
	// Keep são as requisições do cenário base que continuam na carga: "MÉTODO /caminho" de um
	// endpoint ou o nome de uma jornada. Vazio = todas.
	Keep []string `json:"keep,omitempty"`
	// Journeys são jornadas novas, só do experimento (ex.: a requisição suspeita com a
	// conferência de que a resposta está certa). Somam-se às mantidas.
	Journeys []scenario.Journey `json:"journeys,omitempty"`
	// Users são usuários do alvo acrescentados ao login do cenário só para o "entrar como" dos
	// passos (ex.: a vítima de um teste de acesso a recurso de outra pessoa). Pedem login no cenário.
	Users []scenario.Credential `json:"users,omitempty"`
	// UsersPerRun faz cada execução usar a próxima faixa de N usuários do login (contas novas a
	// cada execução, para sintoma que depende de estado que se esgota, como um limite por conta).
	// 0 = o do cenário base.
	UsersPerRun int `json:"usersPerRun,omitempty"`
	// Invariants são invariantes só do experimento (Etapa 2), somadas às do cenário base: uma
	// regra conferida durante a execução, com prova (ex.: "maria nunca lê a chave do joão").
	// O critério invariant_violations conta as violações.
	Invariants []scenario.Invariant `json:"invariants,omitempty"`
	// Faults substituem as falhas do cenário base (vazio = nenhuma falha).
	Faults []scenario.Fault `json:"faults,omitempty"`
	// ProbePath é o endpoint da sonda no modo só caos; vazio = o do cenário.
	ProbePath string `json:"probePath,omitempty"`
	// Criteria descrevem o sintoma; a execução reproduz a suspeita quando todos valem.
	Criteria []Criterion `json:"criteria"`
	// Repetitions é quantas execuções válidas decidem (padrão 2).
	Repetitions int `json:"repetitions,omitempty"`
}

// Limites do plano.
const (
	DefaultRepetitions = 2
	MaxRepetitions     = 5
	MaxCriteria        = 6
	// MaxDuration limita cada execução de uma hipótese: o experimento é para provocar um sintoma,
	// não para um teste de resistência.
	MaxDuration = 600
)

// Reps devolve as repetições do plano (com o padrão).
func (p Plan) Reps() int {
	if p.Repetitions <= 0 {
		return DefaultRepetitions
	}
	return p.Repetitions
}

// Apply devolve o cenário derivado: o base com as mudanças do plano. O base não é alterado.
func (p Plan) Apply(base scenario.Scenario) (scenario.Scenario, error) {
	sc := base
	if p.Mode != "" {
		sc.Mode = p.Mode
	}
	if p.Profile != nil {
		sc.Profile = *p.Profile
	}
	if p.ProbePath != "" {
		sc.ProbePath = p.ProbePath
	}
	if (len(p.Users) > 0 || p.UsersPerRun > 0) && base.Auth == nil {
		return sc, errors.New("o plano mexe nos usuários do login, mas o cenário não tem login dos usuários virtuais")
	}
	if p.UsersPerRun > 0 {
		a := *base.Auth
		a.UsersPerRun = p.UsersPerRun
		sc.Auth = &a
		base.Auth = &a // os usuários extras abaixo partem desta cópia
	}
	if len(p.Users) > 0 {
		a := *base.Auth
		a.Users = append([]scenario.Credential(nil), base.Auth.Users...)
		for _, u := range p.Users {
			if !a.HasUser(u.Username) {
				u.OnlyAs = true
				a.Users = append(a.Users, u)
			}
		}
		sc.Auth = &a
	}
	if len(p.Invariants) > 0 {
		sc.Invariants = append([]scenario.Invariant(nil), base.Invariants...)
		for i, inv := range p.Invariants {
			if inv.ID == "" {
				inv.ID = fmt.Sprintf("h%d", i+1)
			}
			for _, b := range base.Invariants {
				if b.ID == inv.ID {
					return sc, fmt.Errorf("a invariante %q do plano já existe no cenário base", inv.ID)
				}
			}
			sc.Invariants = append(sc.Invariants, inv)
		}
	}
	sc.Faults = append([]scenario.Fault(nil), p.Faults...)
	for i := range sc.Faults {
		if sc.Faults[i].ID == "" {
			sc.Faults[i].ID = fmt.Sprintf("f%d", i+1)
		}
	}

	keep := map[string]bool{}
	for _, k := range p.Keep {
		keep[normKey(k)] = true
	}
	used := map[string]bool{}
	kept := func(key string) bool {
		if len(keep) == 0 {
			return true
		}
		if keep[normKey(key)] {
			used[normKey(key)] = true
			return true
		}
		return false
	}
	if len(p.Journeys) > 0 || base.UsesJourneys() {
		// Jornadas novas pedem o cenário em jornadas: endpoints mantidos viram jornadas de um passo.
		var js []scenario.Journey
		if base.UsesJourneys() {
			for _, j := range base.Journeys {
				if kept(j.Name) {
					js = append(js, j)
				}
			}
		} else {
			for _, e := range base.Endpoints {
				key := strings.ToUpper(e.Method) + " " + e.Path
				if kept(key) {
					js = append(js, scenario.Journey{Name: key, Weight: max(e.Weight, 1), Steps: []scenario.Step{{
						Name: key, Method: e.Method, Path: e.Path, Body: e.Body, Headers: e.Headers}}})
				}
			}
		}
		js = append(js, p.Journeys...)
		sc.Journeys, sc.Endpoints = js, nil
	} else {
		var es []scenario.Endpoint
		for _, e := range base.Endpoints {
			if kept(strings.ToUpper(e.Method) + " " + e.Path) {
				es = append(es, e)
			}
		}
		sc.Endpoints = es
	}
	for k := range keep {
		if !used[k] {
			return sc, fmt.Errorf("o plano mantém %q, que não existe no cenário base", k)
		}
	}
	if err := p.validate(sc); err != nil {
		return sc, err
	}
	if err := sc.Validate(); err != nil {
		return sc, err
	}
	return sc, nil
}

func normKey(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func (p Plan) validate(sc scenario.Scenario) error {
	var errs []string
	if p.Repetitions < 0 || p.Repetitions > MaxRepetitions {
		errs = append(errs, fmt.Sprintf("repetições devem estar entre 1 e %d", MaxRepetitions))
	}
	if sc.Profile.DurationSeconds > MaxDuration {
		errs = append(errs, fmt.Sprintf("cada execução do experimento pode durar até %d s", MaxDuration))
	}
	if len(p.Criteria) == 0 {
		errs = append(errs, "o plano precisa de pelo menos um critério (o sintoma que confirma a suspeita)")
	}
	if len(p.Criteria) > MaxCriteria {
		errs = append(errs, fmt.Sprintf("no máximo %d critérios", MaxCriteria))
	}
	for i, c := range p.Criteria {
		if err := c.validate(sc); err != nil {
			errs = append(errs, fmt.Sprintf("critério %d: %v", i+1, err))
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}
