// Package hypothesis é a Etapa 3 do "motor de prova": a IA lê o código do alvo e levanta
// suspeitas (consulta N+1, pool pequeno, falta de timeout, rota sem checagem de dono...); cada
// suspeita vira um experimento executável (internal/oracle) que roda contra o alvo de verdade e
// termina confirmada, refutada ou inconclusiva por uma regra sem IA. Uma suspeita confirmada
// segue para o ciclo de correção (patch → PR → re-teste A/B), que confere se o sintoma some.
//
// A IA só suspeita e explica; quem prova é o experimento.
package hypothesis

import (
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ai"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/coderepo"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/oracle"
)

// Axis é o eixo da suspeita.
type Axis string

const (
	Performance Axis = "performance" // lento ou caro sob carga
	Resilience  Axis = "resilience"  // se comporta mal quando uma dependência falha
	Security    Axis = "security"    // responde o que não devia (autorização, validação, vazamento)
)

// Status é onde a hipótese está.
type Status string

const (
	Proposed     Status = "proposed"     // plano válido, esperando alguém mandar rodar
	NotRunnable  Status = "not_runnable" // o plano não roda no cenário (Invalid diz por quê); dá para editar
	Queued       Status = "queued"       // na fila: roda quando o app estiver livre
	Running      Status = "running"      // execuções em andamento
	Confirmed    Status = "confirmed"    // o sintoma se repetiu
	Refuted      Status = "refuted"      // o sintoma não apareceu
	Inconclusive Status = "inconclusive" // apareceu às vezes, ou faltaram execuções válidas
	Failed       Status = "failed"       // o experimento não chegou ao fim (Error diz por quê)
	Dismissed    Status = "dismissed"    // descartada por uma pessoa
)

// Done diz se a hipótese não está rodando nem na fila.
func (s Status) Done() bool { return s != Queued && s != Running }

// CodeRef é o trecho do código que levantou a suspeita.
type CodeRef struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet,omitempty"`
	URL     string `json:"url,omitempty"`
	// Missing: o arquivo citado não existe no commit lido (a IA errou o caminho).
	Missing bool `json:"missing,omitempty"`
}

// Code é a versão do código que a IA leu.
type Code struct {
	coderepo.Snapshot
	FilesRead []string `json:"filesRead,omitempty"`
}

// Hypothesis é uma suspeita com o experimento que a prova ou refuta.
type Hypothesis struct {
	ID           string `json:"id"`
	ScenarioID   string `json:"scenarioId"`
	GenerationID string `json:"generationId"`
	// Priority é a ordem dada pela IA (1 = a mais importante).
	Priority int    `json:"priority"`
	Axis     Axis   `json:"axis"`
	Title    string `json:"title"`
	// Suspicion é o que no código levanta a suspeita e por quê; Prediction é o que deve
	// acontecer no experimento se ela for verdadeira.
	Suspicion  string    `json:"suspicion"`
	Prediction string    `json:"prediction"`
	Evidence   []CodeRef `json:"evidence"`
	Code       *Code     `json:"code,omitempty"`

	Plan oracle.Plan `json:"plan"`
	// Invalid diz por que o plano não roda no cenário atual ("" = roda).
	Invalid string `json:"invalid,omitempty"`
	// PlanEditedBy é quem mudou o plano proposto pela IA ("" = o plano é o da IA).
	PlanEditedBy string `json:"planEditedBy,omitempty"`

	Status Status `json:"status"`
	Error  string `json:"error,omitempty"`
	// Trials são as execuções do experimento, avaliadas pelo oráculo; Decision junta todas.
	Trials   []oracle.Evaluation `json:"trials"`
	Decision *oracle.Decision    `json:"decision,omitempty"`

	// FixIDs são as tentativas de correção abertas a partir desta hipótese (internal/fix).
	// FixChecks é o oráculo da hipótese no re-teste de cada correção (as duas versões).
	FixChecks []FixCheck `json:"fixChecks,omitempty"`
	FixIDs    []string   `json:"fixIds,omitempty"`
	// RegressionScenarioID é o cenário salvo a partir do experimento, para rodar de novo (gate).
	RegressionScenarioID string `json:"regressionScenarioId,omitempty"`

	CreatedAt time.Time  `json:"createdAt"`
	RunBy     string     `json:"runBy,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

// GenStatus é o estado de uma geração.
type GenStatus string

const (
	GenRunning GenStatus = "running"
	GenDone    GenStatus = "done"
	GenFailed  GenStatus = "failed"
)

// Generation é um pedido à IA para ler o código e levantar hipóteses.
type Generation struct {
	ID         string    `json:"id"`
	ScenarioID string    `json:"scenarioId"`
	Status     GenStatus `json:"status"`
	Error      string    `json:"error,omitempty"`
	// Overview é a visão geral da IA sobre o código (arquitetura, pontos de atenção).
	Overview string       `json:"overview,omitempty"`
	Count    int          `json:"count"`
	Code     *Code        `json:"code,omitempty"`
	Provider string       `json:"provider,omitempty"`
	Usage    *ai.Response `json:"usage,omitempty"`
	// BaseRunID é a execução do cenário usada para calibrar os limites ("" = nenhuma).
	BaseRunID string     `json:"baseRunId,omitempty"`
	CreatedBy string     `json:"createdBy,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}
