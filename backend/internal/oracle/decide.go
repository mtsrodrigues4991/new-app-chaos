package oracle

import "fmt"

// Outcome é a decisão sobre uma suspeita depois das execuções.
type Outcome string

const (
	// Confirmed: o sintoma apareceu em todas as execuções válidas (pelo menos Reps).
	Confirmed Outcome = "confirmed"
	// Refuted: o sintoma não apareceu em nenhuma execução válida (pelo menos Reps).
	Refuted Outcome = "refuted"
	// Inconclusive: apareceu em umas e não em outras, ou faltaram execuções válidas.
	Inconclusive Outcome = "inconclusive"
)

// Decision é a decisão com o resumo que a justifica.
type Decision struct {
	Outcome    Outcome `json:"outcome"`
	Valid      int     `json:"valid"`
	Reproduced int     `json:"reproduced"`
	Reason     string  `json:"reason"`
}

// Decide junta as avaliações: a suspeita só é confirmada se o sintoma se repete. Um sintoma que
// aparece numa execução e some na outra é ruído até prova em contrário.
func Decide(evals []Evaluation, reps int) Decision {
	d := Decision{}
	for _, e := range evals {
		if !e.Valid {
			continue
		}
		d.Valid++
		if e.Reproduced {
			d.Reproduced++
		}
	}
	switch {
	case d.Valid < reps:
		d.Outcome = Inconclusive
		d.Reason = fmt.Sprintf("só %d de %d execuções válidas", d.Valid, reps)
	case d.Reproduced == d.Valid:
		d.Outcome = Confirmed
		d.Reason = fmt.Sprintf("o sintoma apareceu nas %d execuções válidas", d.Valid)
	case d.Reproduced == 0:
		d.Outcome = Refuted
		d.Reason = fmt.Sprintf("o sintoma não apareceu em nenhuma das %d execuções válidas", d.Valid)
	default:
		d.Outcome = Inconclusive
		d.Reason = fmt.Sprintf("o sintoma apareceu em %d de %d execuções válidas: não se repete", d.Reproduced, d.Valid)
	}
	return d
}

// NeedMore diz se ainda vale rodar mais uma execução: faltam válidas e não passou do teto
// (as repetições mais 2, para repor execuções inválidas).
func NeedMore(evals []Evaluation, reps int) bool {
	valid := 0
	for _, e := range evals {
		if e.Valid {
			valid++
		}
	}
	return valid < reps && len(evals) < reps+2
}
