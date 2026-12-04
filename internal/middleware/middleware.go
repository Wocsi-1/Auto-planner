package middleware

import (
	"context"
	"log"
	"net/http"
	"time"

	"auto-planner/internal/models"
	"auto-planner/internal/storage"
)

// ContextKey тип для ключей контекста
type ContextKey string

const (
	UserContextKey ContextKey = "user"
)

// LoggingMiddleware логирует запросы: метод, путь, статус, время
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Обертка для захвата статус-кода
		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		next.ServeHTTP(wrapped, r)

		duration := time.Since(start)
		log.Printf("%s %s %d %v", r.Method, r.URL.Path, wrapped.statusCode, duration)
	})
}

// responseWriter обертка для захвата статус-кода
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// AuthMiddleware проверяет токен авторизации
func AuthMiddleware(store storage.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("Authorization")
			if token == "" {
				writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Missing authorization token", "")
				return
			}

			// Убираем префикс "Bearer " если есть
			if len(token) > 7 && token[:7] == "Bearer " {
				token = token[7:]
			}

			ctx := r.Context()
			user, err := store.GetUserByToken(ctx, token)
			if err != nil {
				if err == models.ErrNotFound {
					writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid token", "")
					return
				}
				writeError(w, http.StatusInternalServerError, "INTERNAL", "Auth error", "")
				return
			}

			// Добавляем пользователя в контекст
			ctx = contextWithUser(ctx, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// GetUserFromContext извлекает пользователя из контекста
func GetUserFromContext(r *http.Request) *models.User {
	if user, ok := r.Context().Value(UserContextKey).(*models.User); ok {
		return user
	}
	return nil
}

// contextWithUser добавляет пользователя в контекст
func contextWithUser(ctx context.Context, user *models.User) context.Context {
	return context.WithValue(ctx, UserContextKey, user)
}

// MiddlewareChain объединяет middleware в цепочку в правильном порядке:
// 1. Logging (внешний) - видит всё, включая ошибки авторизации
// 2. Auth - проверяет токен перед бизнес-логикой
// 3. Handler - сама логика
func MiddlewareChain(store storage.Store, handler http.Handler) http.Handler {
	// Порядок важен: logging оборачивает auth, auth оборачивает handler
	// Так logging увидит и 401 от auth
	return LoggingMiddleware(AuthMiddleware(store)(handler))
}

// writeError пишет JSON-ошибку
func writeError(w http.ResponseWriter, status int, code, message, field string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// Простой JSON без лишних зависимостей
	var fieldStr string
	if field != "" {
		fieldStr = `, "field": "` + field + `"`
	}
	w.Write([]byte(`{"code": "` + code + `", "message": "` + message + `"` + fieldStr + `}`))
}