package startup_system_user

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/lib/model/user"
	"srmt-admin/internal/storage"
)

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// mockSystemUserCreator records how it was called so tests can assert that
// the user is created only when missing and reused otherwise.
type mockSystemUserCreator struct {
	existingUser *user.Model
	getErr       error

	addedContact  bool
	addedUser     bool
	newUserID     int64
	addContactErr error
	addUserErr    error
}

func (m *mockSystemUserCreator) GetUserByLogin(_ context.Context, _ string) (*user.Model, string, error) {
	if m.getErr != nil {
		return nil, "", m.getErr
	}
	return m.existingUser, "", nil
}

func (m *mockSystemUserCreator) AddContact(_ context.Context, _ dto.AddContactRequest) (int64, error) {
	if m.addContactErr != nil {
		return 0, m.addContactErr
	}
	m.addedContact = true
	return 777, nil
}

func (m *mockSystemUserCreator) AddUser(_ context.Context, _ string, _ []byte, _ int64) (int64, error) {
	if m.addUserErr != nil {
		return 0, m.addUserErr
	}
	m.addedUser = true
	return m.newUserID, nil
}

// Creates the user when GetUserByLogin reports "not found", and returns its id.
func TestEnsureSystemUser_CreatesWhenMissing(t *testing.T) {
	m := &mockSystemUserCreator{getErr: storage.ErrUserNotFound, newUserID: 42}

	id, err := EnsureSystemUser(context.Background(), newTestLogger(), m)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 42 {
		t.Errorf("id: want 42 (new user), got %d", id)
	}
	if !m.addedContact || !m.addedUser {
		t.Errorf("expected contact+user created; addedContact=%v addedUser=%v", m.addedContact, m.addedUser)
	}
}

// Idempotent: when the user already exists, reuse it — no create calls.
func TestEnsureSystemUser_ReusesWhenExists(t *testing.T) {
	m := &mockSystemUserCreator{existingUser: &user.Model{ID: 7}}

	id, err := EnsureSystemUser(context.Background(), newTestLogger(), m)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 7 {
		t.Errorf("id: want 7 (existing user), got %d", id)
	}
	if m.addedContact || m.addedUser {
		t.Errorf("must not create when user exists; addedContact=%v addedUser=%v", m.addedContact, m.addedUser)
	}
}

// A lookup error other than "not found" is propagated, not swallowed.
func TestEnsureSystemUser_PropagatesLookupError(t *testing.T) {
	m := &mockSystemUserCreator{getErr: errors.New("db down")}

	_, err := EnsureSystemUser(context.Background(), newTestLogger(), m)
	if err == nil {
		t.Fatalf("expected error to propagate, got nil")
	}
}
