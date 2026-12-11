package sign_in

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"srmt-admin/internal/lib/model/user"
	"srmt-admin/internal/storage"
	"srmt-admin/internal/token"
)

// missingUserRepo behaves like repo.GetUserByLogin for an unknown login.
type missingUserRepo struct{}

func (missingUserRepo) GetUserByLogin(context.Context, string) (*user.Model, string, error) {
	return nil, "", storage.ErrNotFound
}

type unusedTokens struct{}

func (unusedTokens) Create(*user.Model) (token.Pair, error) { return token.Pair{}, nil }
func (unusedTokens) GetRefreshTTL() time.Duration          { return time.Hour }

func TestSignIn_UnknownLoginIsInvalidCredentials(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := New(log, missingUserRepo{}, unusedTokens{})

	body := strings.NewReader(`{"name":"nobody","password":"wrongpassword1"}`)
	req := httptest.NewRequest(http.MethodPost, "/auth/sign-in", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid credentials") {
		t.Fatalf("body = %s, want it to mention invalid credentials", rec.Body.String())
	}
}
