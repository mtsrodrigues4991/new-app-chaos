package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/mtsrodrigues4991/new-app-chaos/backend/internal/postman"
)

// importPostman traduz uma collection do Postman (o corpo da requisição) em jornadas. Não salva
// nada: o editor mostra o resultado e os avisos, e a pessoa ajusta antes de salvar o cenário.
func (s *Server) importPostman(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, postman.MaxBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(data) > postman.MaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, errors.New("a collection passa de 5 MB"))
		return
	}
	res, err := postman.Import(data)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
