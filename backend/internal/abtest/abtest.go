// Package abtest compara duas versões de uma aplicação no Kubernetes: constrói as imagens das
// duas pelo mesmo pipeline de CI, sobe uma cópia recém-criada de cada no ambiente efêmero, roda
// o experimento A/B e apaga as cópias. É o caminho comum do re-teste das correções (fix), do gate
// de release (gate) e dos experimentos gerados a partir do código.
//
// Quem chama decide o que fazer com o resultado (comentar no PR, aprovar ou barrar um release).
package abtest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ephemeral"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ghpr"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
)

// Stage é a etapa da comparação.
type Stage string

const (
	StageBuilding  Stage = "building"  // o CI constrói as imagens de A e de B
	StageDeploying Stage = "deploying" // as duas cópias sobem no ambiente efêmero
	StageTesting   Stage = "testing"   // o experimento A/B roda
	StageDone      Stage = "done"      // terminou com uma decisão
	StageFailed    Stage = "failed"    // não chegou a uma decisão (Note diz por quê)
	StageSkipped   Stage = "skipped"   // não se aplica (Note diz por quê)
)

// Builder constrói imagens no CI (o ghpr.Client).
type Builder interface {
	BuildImage(ctx context.Context, b ghpr.Build, poll time.Duration) (ghpr.BuildRun, error)
}

// Envs sobe e apaga as cópias A e B (o ephemeral.Kube).
type Envs interface {
	Ready() string
	Create(ctx context.Context, id string, src scenario.Target, imageA, imageB string) (ephemeral.Env, error)
	Delete(ctx context.Context, id string) error
}

// Experiments roda o experimento (o experiment.Manager).
type Experiments interface {
	Start(ctx context.Context, spec experiment.Spec, sc scenario.Scenario) (experiment.Experiment, error)
	Get(ctx context.Context, id string) (experiment.Experiment, error)
}

// Prazos.
const (
	BuildTimeout      = 25 * time.Minute
	ExperimentTimeout = 3 * time.Hour
)

// Pipeline junta o CI, o ambiente efêmero e a fila de experimentos.
type Pipeline struct {
	Builder     Builder
	Envs        Envs
	Experiments Experiments
	// Poll é o intervalo das consultas ao CI e ao experimento (0 = 5 s).
	Poll time.Duration
}

func (p *Pipeline) poll() time.Duration {
	if p.Poll > 0 {
		return p.Poll
	}
	return 5 * time.Second
}

// Ready diz por que a comparação não pode rodar com este cenário ("" = pode).
func (p *Pipeline) Ready(sc scenario.Scenario) string {
	switch {
	case p == nil || p.Builder == nil || p.Envs == nil || p.Experiments == nil:
		return "o re-teste A/B não está configurado neste ambiente"
	case sc.Code == nil || sc.Code.BuildWorkflow == "" || sc.Code.Image == "":
		return "o cenário não diz como construir a imagem (workflow de build e imagem, em \"Código da aplicação\")"
	case sc.Target.EffectivePlatform() != scenario.PlatformKubernetes:
		return "o re-teste A/B só existe para alvos no Kubernetes"
	}
	return p.Envs.Ready()
}

// Error diz em que passo a comparação parou.
type Error struct {
	What string // ex.: "O build da imagem não terminou"
	Err  error
}

func (e *Error) Error() string { return e.What + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func stepErr(what string, err error) error { return &Error{What: what, Err: err} }

// Version é uma das duas versões a construir.
type Version struct {
	Ref string // commit ou branch do repositório da aplicação
	Tag string // tag da imagem (única: o mesmo commit reconstruído não sai com o mesmo digest)
}

// Images são as imagens construídas e as execuções do CI que as construíram.
type Images struct {
	ImageA string         `json:"imageA,omitempty"`
	ImageB string         `json:"imageB,omitempty"`
	BuildA *ghpr.BuildRun `json:"buildA,omitempty"`
	BuildB *ghpr.BuildRun `json:"buildB,omitempty"`
}

// Build constrói A e B ao mesmo tempo, pelo workflow do cenário (code). repo é o repositório da
// aplicação. As duas versões saem do mesmo pipeline: comparar a imagem que já estava implantada
// com uma recém-construída mediria também a diferença de build. progress é chamado a cada
// mudança em im (pode ser nil); as chamadas não são simultâneas.
func (p *Pipeline) Build(ctx context.Context, code scenario.CodeRepo, repo string, a, b Version, im *Images, progress func()) error {
	// O workflow de build pode estar noutro repositório (Code.BuildRepo), que recebe o da aplicação.
	buildRepo, dispatchRef, source := repo, code.Branch, ""
	if code.BuildRepo != "" && code.BuildRepo != repo {
		buildRepo, dispatchRef, source = code.BuildRepo, code.BuildBranch, repo
	}
	if dispatchRef == "" {
		dispatchRef = "main"
	}
	im.ImageA, im.ImageB = code.Image+":"+a.Tag, code.Image+":"+b.Tag
	var mu sync.Mutex
	changed := func() {
		if progress != nil {
			progress()
		}
	}
	mu.Lock()
	changed()
	mu.Unlock()

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, v := range []struct {
		ver Version
		run **ghpr.BuildRun
	}{{a, &im.BuildA}, {b, &im.BuildB}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bctx, cancel := context.WithTimeout(ctx, BuildTimeout)
			defer cancel()
			run, err := p.Builder.BuildImage(bctx, ghpr.Build{Repo: buildRepo, Workflow: code.BuildWorkflow, DispatchRef: dispatchRef, Ref: v.ver.Ref, Tag: v.ver.Tag, Source: source}, p.poll())
			mu.Lock()
			defer mu.Unlock()
			if run.ID != 0 {
				*v.run = &run
				changed()
			}
			errs[i] = err
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return stepErr(fmt.Sprintf("O build da imagem de %s não terminou", []string{"A", "B"}[i]), err)
		}
	}
	return nil
}

// Compared é o que a comparação deixou: o experimento (com as execuções de cada lado) e se as
// cópias foram apagadas.
type Compared struct {
	Experiment experiment.Experiment
	CleanedUp  bool
	// CleanupError diz por que as cópias ficaram no cluster ("" = apagadas ou nunca criadas).
	CleanupError string
}

// Compare sobe as cópias de A e de B (envID as identifica no cluster), roda o experimento com o
// cenário sc (o alvo dele é só o molde das cópias; pode ser um cenário derivado, que não existe
// no banco) e apaga as cópias em qualquer desfecho. spec.B é preenchido aqui. stage é chamado a
// cada passo (StageDeploying, StageTesting com o id do experimento); pode ser nil.
//
// Devolve o experimento mesmo quando ele não chega a uma decisão (o erro diz isso).
func (p *Pipeline) Compare(ctx context.Context, envID string, sc scenario.Scenario, spec experiment.Spec, imageA, imageB string, stage func(s Stage, experimentID string)) (out Compared, err error) {
	report := func(s Stage, id string) {
		if stage != nil {
			stage(s, id)
		}
	}
	report(StageDeploying, "")
	// Daqui em diante pode haver objetos no cluster: apagar é a última coisa que acontece, sempre.
	defer func() {
		bg, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := p.Envs.Delete(bg, envID); err != nil {
			out.CleanupError = err.Error()
		} else {
			out.CleanedUp = true
		}
	}()
	env, cerr := p.Envs.Create(ctx, envID, sc.Target, imageA, imageB)
	if cerr != nil {
		return out, stepErr("As versões A e B não subiram", cerr)
	}

	scA := sc
	scA.Target = env.A
	spec.B = &env.B
	ectx, cancel := context.WithTimeout(ctx, ExperimentTimeout)
	defer cancel()
	var e experiment.Experiment
	for { // outro experimento em andamento: espera a vez
		e, err = p.Experiments.Start(ectx, spec, scA)
		if !errors.Is(err, experiment.ErrBusy) {
			break
		}
		select {
		case <-ectx.Done():
			err = ectx.Err()
		case <-time.After(p.poll()):
			continue
		}
		break
	}
	if err != nil {
		return out, stepErr("O experimento não começou", err)
	}
	out.Experiment = e
	report(StageTesting, e.ID)
	for !e.Status.Done() {
		select {
		case <-ectx.Done():
			return out, stepErr("O experimento não terminou a tempo", ectx.Err())
		case <-time.After(p.poll()):
		}
		if got, err := p.Experiments.Get(ectx, e.ID); err == nil {
			e = got
			out.Experiment = e
		}
	}
	if e.Status != experiment.Completed || e.Result == nil {
		return out, stepErr("O experimento não chegou a uma decisão", fmt.Errorf("%s %s", e.Status, strings.TrimSpace(e.Error)))
	}
	return out, nil
}
