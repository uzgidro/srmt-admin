package startup_admin

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/lib/model/role"
	"srmt-admin/internal/lib/model/user"
	"srmt-admin/internal/storage"
)

// fakeAdminCreator mimics the real repo: a missing user is reported as
// storage.ErrNotFound, the same error repo.GetUserByLogin returns.
type fakeAdminCreator struct {
	addedUser    bool
	assignedRole bool
}

func (f *fakeAdminCreator) AddUser(_ context.Context, _ string, _ []byte, _ int64) (int64, error) {
	f.addedUser = true
	return 5, nil
}

func (f *fakeAdminCreator) AddContact(_ context.Context, _ dto.AddContactRequest) (int64, error) {
	return 1, nil
}

func (f *fakeAdminCreator) GetUserByLogin(_ context.Context, _ string) (*user.Model, string, error) {
	return nil, "", storage.ErrNotFound
}

func (f *fakeAdminCreator) GetRoleByName(_ context.Context, _ string) (role.Model, error) {
	return role.Model{ID: 3, Name: defaultAdminRole}, nil
}

func (f *fakeAdminCreator) AddRole(_ context.Context, _ string, _ string) (int64, error) {
	return 3, nil
}

func (f *fakeAdminCreator) GetUserRoles(_ context.Context, _ int64) ([]role.Model, error) {
	return nil, nil
}

func (f *fakeAdminCreator) AssignRole(_ context.Context, _, _ int64) error {
	f.assignedRole = true
	return nil
}

func TestEnsureAdminExists_CreatesUserWhenNotFound(t *testing.T) {
	f := &fakeAdminCreator{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := EnsureAdminExists(context.Background(), log, f); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !f.addedUser || !f.assignedRole {
		t.Errorf("expected user created and role assigned; addedUser=%v assignedRole=%v", f.addedUser, f.assignedRole)
	}
}
