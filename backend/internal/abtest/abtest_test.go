package abtest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ephemeral"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/experiment"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/ghpr"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/scenario"
	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/stats"
)

type builder struct {
	mu      sync.Mutex
	builds  []ghpr.Build
	failTag string
	started chan struct{} // recebe um sinal por build que começou
	release chan struct{} // fechado para os builds terminarem
}

func (f *builder) BuildImage(_ context.Context, b ghpr.Build, _ time.Duration) (ghpr.BuildRun, error) {
	f.mu.Lock()
	f.builds = append(f.builds, b)
	f.mu.Unlock()
	if f.started != nil {
		f.started <- struct{}{}
		<-f.release
	}
	if b.Tag == f.failTag {
		return ghpr.BuildRun{ID: 2, Status: "completed", Conclusion: "failure"}, ghpr.ErrBuildFailed
	}
	return ghpr.BuildRun{ID: 1, Status: "completed", Conclusion: "success"}, nil
}

type envs struct {
	mu      sync.Mutex
	src     scenario.Target
	deleted []string
	err     error
}

func (f *envs) Ready() string { return "" }
func (f *envs) Create(_ context.Context, id string, src scenario.Target, a, b string) (ephemeral.Env, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.src = src
	if f.err != nil {
		return ephemeral.Env{}, f.err
	}
	t := func(arm string) scenario.Target {
		return scenario.Target{Platform: scenario.PlatformKubernetes, Namespace: "efemero", Deployment: id + "-" + arm, BaseURL: "http://" + id + "-" + arm}
	}
	return ephemeral.Env{ID: id, A: t("a"), B: t("b")}, nil
}
func (f *envs) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return nil
}

type exps struct {
	mu     sync.Mutex
	sc     scenario.Scenario
	spec   experiment.Spec
	busy   int // quantas vezes responder "ocupado" antes de começar
	status experiment.Status
}

func (f *exps) Start(_ context.Context, spec experiment.Spec, sc scenario.Scenario) (experiment.Experiment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy > 0 {
		f.busy--
		return experiment.Experiment{}, experiment.ErrBusy
	}
	f.sc, f.spec = sc, spec
	return experiment.Experiment{ID: "e1", Spec: spec, Status: experiment.Running}, nil
}
func (f *exps) Get(_ context.Context, id string) (experiment.Experiment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.status
	if st == "" {
		st = experiment.Completed
	}
	e := experiment.Experiment{ID: id, Spec: f.spec, Status: st, Runs: []experiment.ArmRun{{Arm: "A", RunID: "r1"}, {Arm: "B", RunID: "r2"}}}
	if st == experiment.Completed {
		e.Result = &experiment.Result{Outcome: stats.Worsened}
	}
	return e, nil
}

func k8s() scenario.Scenario {
	return scenario.Scenario{ID: "sc", Name: "pix", Mode: scenario.ModeLoad,
		Target: scenario.Target{Platform: scenario.PlatformKubernetes, Namespace: "pix", Deployment: "pix-api", BaseURL: "http://pix-api.pix:8080"},
		Code:   &scenario.CodeRepo{Repo: "dono/app", Branch: "master", BuildWorkflow: "nac-build.yml", Image: "ghcr.io/dono/app", BuildRepo: "dono/ferramenta"}}
}

// Os dois builds rodam ao mesmo tempo, no repositório do workflow, com o da aplicação no input.
func TestBuildRunsBothAtOnce(t *testing.T) {
	b := &builder{started: make(chan struct{}, 2), release: make(chan struct{})}
	p := &Pipeline{Builder: b, Envs: &envs{}, Experiments: &exps{}, Poll: time.Millisecond}
	var im Images
	done := make(chan error)
	go func() {
		done <- p.Build(context.Background(), *k8s().Code, "dono/app", Version{"aaa", "t-a"}, Version{"bbb", "t-b"}, &im, nil)
	}()
	for range 2 {
		select {
		case <-b.started:
		case <-time.After(5 * time.Second):
			t.Fatal("os dois builds deveriam começar sem esperar um ao outro")
		}
	}
	close(b.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if im.ImageA != "ghcr.io/dono/app:t-a" || im.ImageB != "ghcr.io/dono/app:t-b" || im.BuildA == nil || im.BuildB == nil {
		t.Fatalf("imagens: %+v", im)
	}
	for _, x := range b.builds {
		if x.Repo != "dono/ferramenta" || x.DispatchRef != "main" || x.Source != "dono/app" {
			t.Fatalf("build: %+v", x)
		}
	}
}

func TestBuildSaysWhichSideFailed(t *testing.T) {
	p := &Pipeline{Builder: &builder{failTag: "t-b"}, Envs: &envs{}, Experiments: &exps{}}
	err := p.Build(context.Background(), *k8s().Code, "dono/app", Version{"aaa", "t-a"}, Version{"bbb", "t-b"}, &Images{}, nil)
	var se *Error
	if !errors.As(err, &se) || !strings.Contains(se.What, "de B") || !errors.Is(err, ghpr.ErrBuildFailed) {
		t.Fatalf("erro: %v", err)
	}
}

// O cenário passado é usado como está (pode ser um derivado que não existe no banco), o alvo dele
// é só o molde das cópias, e o experimento volta com as execuções de cada lado.
func TestCompareUsesTheGivenScenarioAndCleansUp(t *testing.T) {
	en, ex := &envs{}, &exps{busy: 2}
	p := &Pipeline{Builder: &builder{}, Envs: en, Experiments: ex, Poll: time.Millisecond}
	sc := k8s()
	sc.Name = "derivado"
	var stages []Stage
	res, err := p.Compare(context.Background(), "env1", sc, experiment.Spec{ScenarioID: "sc"}, "img:a", "img:b", func(s Stage, _ string) { stages = append(stages, s) })
	if err != nil {
		t.Fatal(err)
	}
	if !res.CleanedUp || len(en.deleted) != 1 || en.deleted[0] != "env1" || en.src.Deployment != "pix-api" {
		t.Fatalf("cópias: %+v %+v", res, en)
	}
	if ex.sc.Name != "derivado" || ex.sc.Target.Deployment != "env1-a" || ex.spec.B == nil || ex.spec.B.Deployment != "env1-b" {
		t.Fatalf("experimento: %+v %+v", ex.sc.Target, ex.spec.B)
	}
	if res.Experiment.Result == nil || len(res.Experiment.Runs) != 2 || res.Experiment.Runs[1].RunID != "r2" {
		t.Fatalf("resultado: %+v", res.Experiment)
	}
	if len(stages) != 2 || stages[0] != StageDeploying || stages[1] != StageTesting {
		t.Fatalf("etapas: %v", stages)
	}
}

func TestCompareFailuresStillCleanUp(t *testing.T) {
	for name, c := range map[string]struct {
		en    *envs
		ex    *exps
		wants string
	}{
		"cópias não sobem":        {&envs{err: errors.New("ImagePullBackOff")}, &exps{}, "não subiram"},
		"experimento sem decisão": {&envs{}, &exps{status: experiment.Failed}, "não chegou a uma decisão"},
	} {
		p := &Pipeline{Builder: &builder{}, Envs: c.en, Experiments: c.ex, Poll: time.Millisecond}
		res, err := p.Compare(context.Background(), "env1", k8s(), experiment.Spec{}, "a", "b", nil)
		if err == nil || !strings.Contains(err.Error(), c.wants) || !res.CleanedUp || len(c.en.deleted) != 1 {
			t.Errorf("%s: %v %+v", name, err, res)
		}
	}
}

func TestReady(t *testing.T) {
	p := &Pipeline{Builder: &builder{}, Envs: &envs{}, Experiments: &exps{}}
	noBuild, docker := k8s(), k8s()
	noBuild.Code = nil
	docker.Target = scenario.Target{Container: "pix"}
	if p.Ready(k8s()) != "" || !strings.Contains(p.Ready(noBuild), "construir a imagem") || !strings.Contains(p.Ready(docker), "Kubernetes") {
		t.Fatal("Ready")
	}
	if !strings.Contains((*Pipeline)(nil).Ready(k8s()), "não está configurado") {
		t.Fatal("Ready sem pipeline")
	}
}
