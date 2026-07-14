// Package startup_system_user bootstraps the non-interactive "system" user
// that owns rows written by background jobs (e.g. the reservoir autofill
// service), so reservoir_data.created_by/updated_by point at a real users row
// and history can tell automatic writes apart from operator input.
package startup_system_user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"golang.org/x/crypto/bcrypt"

	"srmt-admin/internal/lib/dto"
	"srmt-admin/internal/lib/model/user"
	"srmt-admin/internal/storage"
)

const (
	// SystemUserLogin is the login of the automatic-writes user. It is never
	// used to authenticate — the account exists only to satisfy the
	// created_by/updated_by foreign keys and to make automatic rows
	// distinguishable from operator input in history.
	SystemUserLogin   = "static-uz-auto"
	systemContactName = "Система (static.uz)"
)

// SystemUserCreator is the narrow slice of the repo needed to ensure the
// system user exists. Satisfied by *repo.Repo.
type SystemUserCreator interface {
	GetUserByLogin(ctx context.Context, login string) (*user.Model, string, error)
	AddContact(ctx context.Context, req dto.AddContactRequest) (int64, error)
	AddUser(ctx context.Context, login string, passwordHash []byte, contactID int64) (int64, error)
}

// EnsureSystemUser returns the id of the system user, creating it (and its
// contact) on first run. Idempotent: if the user already exists it is reused
// and nothing is written. No role is assigned — the account never logs in.
func EnsureSystemUser(ctx context.Context, log *slog.Logger, creator SystemUserCreator) (int64, error) {
	const op = "startup.ensureSystemUser"
	log = log.With(slog.String("op", op), slog.String("login", SystemUserLogin))

	u, _, err := creator.GetUserByLogin(ctx, SystemUserLogin)
	if err == nil {
		return u.ID, nil
	}
	if !errors.Is(err, storage.ErrUserNotFound) {
		return 0, fmt.Errorf("%s: lookup system user: %w", op, err)
	}

	log.Info("system user not found, creating it")

	contactID, err := creator.AddContact(ctx, dto.AddContactRequest{Name: systemContactName})
	if err != nil {
		return 0, fmt.Errorf("%s: create system contact: %w", op, err)
	}

	// A random-ish, unusable password. The account is not meant for login;
	// we still hash a value so the column is never left blank.
	hash, err := bcrypt.GenerateFromPassword([]byte(SystemUserLogin+"-not-for-login"), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("%s: hash password: %w", op, err)
	}

	userID, err := creator.AddUser(ctx, SystemUserLogin, hash, contactID)
	if err != nil {
		return 0, fmt.Errorf("%s: create system user: %w", op, err)
	}

	log.Info("system user created", slog.Int64("user_id", userID))
	return userID, nil
}
