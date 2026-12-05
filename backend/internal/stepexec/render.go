// Package stepexec executa passos de jornada (scenario.Step) a partir do backend, em Go, com a
// mesma semântica do script do k6 (internal/load/k6.go): coringas {{var}}, geradores
// {{$cpf}}, filtros {{x|mascara}}, conferências e valores guardados da resposta.
//
// O k6 executa as jornadas da carga; este pacote executa o que precisa de prova individual,
// com a requisição e a resposta guardadas: as invariantes (internal/invariant). Qualquer mudança
// de semântica aqui precisa ir também para o JavaScript do k6 (e vice-versa); os testes de
// paridade em stepexec_test.go e em load/k6_test.go descrevem o comportamento esperado.
package stepexec

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var placeholderRe = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

// Context são os números do "usuário virtual" para os geradores {{$vu}} e {{$iter}}.
type Context struct {
	VU   int
	Iter int
}

// Render troca os coringas de t pelos valores. Variável ausente vira texto vazio, como no k6.
func Render(t string, vars map[string]string, c Context) string {
	if !strings.Contains(t, "{{") {
		return t
	}
	return placeholderRe.ReplaceAllStringFunc(t, func(m string) string {
		p := placeholderRe.FindStringSubmatch(m)[1]
		parts := strings.Split(p, "|")
		v := value(strings.TrimSpace(parts[0]), vars, c)
		for _, f := range parts[1:] {
			v = filter(strings.TrimSpace(f), v)
		}
		return v
	})
}

func value(name string, vars map[string]string, c Context) string {
	if strings.HasPrefix(name, "$") {
		g, arg, _ := strings.Cut(name[1:], ":")
		return generate(g, arg, c)
	}
	return vars[name]
}

func filter(name, v string) string {
	switch name {
	case "mascara":
		return mascara(v)
	case "maiusculo":
		return strings.ToUpper(v)
	case "minusculo":
		return strings.ToLower(v)
	case "url":
		return encodeURIComponent(v)
	}
	return v
}

// encodeURIComponent imita a função do JavaScript (url.QueryEscape troca espaço por + e
// escapa caracteres que o JavaScript mantém).
func encodeURIComponent(s string) string {
	const keep = "-_.!~*'()"
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

var (
	onlyDigits11 = regexp.MustCompile(`^\d{11}$`)
	onlyDigits14 = regexp.MustCompile(`^\d{14}$`)
	phoneRe      = regexp.MustCompile(`^\+(\d{2})(\d{2})(\d{4,5})(\d{4})$`)
)

func mascara(s string) string {
	switch {
	case onlyDigits11.MatchString(s):
		return s[:3] + "." + s[3:6] + "." + s[6:9] + "-" + s[9:]
	case onlyDigits14.MatchString(s):
		return s[:2] + "." + s[2:5] + "." + s[5:8] + "/" + s[8:12] + "-" + s[12:]
	}
	if m := phoneRe.FindStringSubmatch(s); m != nil {
		return "+" + m[1] + " (" + m[2] + ") " + m[3] + "-" + m[4]
	}
	return s
}

func rnd(n int64) int64 {
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return time.Now().UnixNano() % n
	}
	return v.Int64()
}

func digits(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + rnd(10))
	}
	return string(b)
}

func dv(nums []int, pesos []int) int {
	s := 0
	for i, n := range nums {
		s += n * pesos[i]
	}
	r := s % 11
	if r < 2 {
		return 0
	}
	return 11 - r
}

func docWithDV(n int, p1, p2 []int) string {
	d := make([]int, n)
	for i := range d {
		d[i] = int(rnd(10))
	}
	d = append(d, dv(d, p1))
	d = append(d, dv(d, p2))
	var b strings.Builder
	for _, x := range d {
		b.WriteByte(byte('0' + x))
	}
	return b.String()
}

var seq atomic.Int64

// sufixo é curto e único dentro do processo (o k6 usa o VU; aqui, um contador).
func sufixo() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 36) + strconv.FormatInt(seq.Add(1), 36) + strconv.FormatInt(rnd(46656), 36)
}

func generate(g, arg string, c Context) string {
	switch g {
	case "celular":
		return "+55119" + digits(8)
	case "cpf":
		return docWithDV(9, []int{10, 9, 8, 7, 6, 5, 4, 3, 2}, []int{11, 10, 9, 8, 7, 6, 5, 4, 3, 2})
	case "cnpj":
		return docWithDV(12, []int{5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}, []int{6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2})
	case "email":
		return "u" + sufixo() + "@exemplo.com"
	case "uuid":
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		b[6] = b[6]&0x0f | 0x40
		b[8] = b[8]&0x3f | 0x80
		return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
	case "randomInt":
		return strconv.FormatInt(rnd(1000000000), 10)
	case "digits":
		n, _ := strconv.Atoi(arg)
		return digits(max(0, n))
	case "timestamp":
		return strconv.FormatInt(time.Now().UnixMilli(), 10)
	case "sufixo":
		return sufixo()
	case "vu":
		return strconv.Itoa(c.VU)
	case "iter":
		return strconv.Itoa(c.Iter)
	}
	return ""
}
