package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

type MiddlewareContextKey string

const (
	UserContextKey MiddlewareContextKey = "user"
)

// AuthenticateAPIKey is the guard of the scrobble endpoints: the request carries
// `Authorization: Token <key>`, and the user behind the key lands in the context.
// It is the only credential the API takes — a session cookie is for the pages,
// which resolve it themselves in web.withUser.
func AuthenticateAPIKey(store db.UserStore) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			l := logger.FromContext(ctx)

			user, err := validateAPIKey(ctx, store, r)
			if err != nil {
				l.Err(err).Msg("authentication failed")
				utils.WriteError(w, "unauthorized", http.StatusUnauthorized)
				return
			}

			if user == nil {
				utils.WriteError(w, "unauthorized", http.StatusUnauthorized)
				return
			}

			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, UserContextKey, user)))
		})
	}
}

func validateAPIKey(ctx context.Context, store db.UserStore, r *http.Request) (*models.User, error) {
	l := logger.FromContext(ctx)

	l.Debug().Msg("ValidateApiKey: Checking if user is already authenticated")

	authH := r.Header.Get("Authorization")
	if authH == "" {
		return nil, nil // no header present, not an error
	}

	var token string
	if strings.HasPrefix(strings.ToLower(authH), "token ") {
		token = strings.TrimSpace(authH[6:]) // strip "Token "
	} else {
		l.Error().Msg("ValidateApiKey: Authorization header must be formatted 'Token {token}'")
		return nil, errors.New("authorization header is invalid")
	}

	u, err := store.GetUserByApiKey(ctx, token)
	if err != nil {
		l.Err(err).Msg("ValidateApiKey: Failed to get user from database using api key")
		return nil, errors.New("internal server error")
	}
	if u == nil {
		l.Debug().Msg("ValidateApiKey: API key does not exist")
		return nil, errors.New("authorization token is invalid")
	}

	return u, nil
}

func GetUserFromContext(ctx context.Context) *models.User {
	user, ok := ctx.Value(UserContextKey).(*models.User)
	if !ok {
		return nil
	}
	return user
}
