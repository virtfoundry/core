package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRespondErrorStatus(t *testing.T) {
	for msg, want := range map[string]int{
		"forbidden":               http.StatusForbidden,
		"role not found":          http.StatusBadRequest,
		"invalid role name: x":    http.StatusBadRequest,
		"something else went bad": http.StatusInternalServerError,
	} {
		w := httptest.NewRecorder()
		respondError(w, errors.New(msg))
		if w.Code != want {
			t.Errorf("%q = %d, want %d", msg, w.Code, want)
		}
	}
}
