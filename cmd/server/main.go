package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"auto-planner/internal/handlers"
	"auto-planner/internal/middleware"
	"auto-planner/internal/storage"
)

func main() {
	// Конфигурация через флаги/переменные окружения
	dbPath := flag.String("db", getEnv("DB_PATH", "planner.db"), "Path to SQLite database")
	port := flag.String("port", getEnv("PORT", "8080"), "HTTP server port")
	flag.Parse()

	// Инициализация хранилища
	store, err := storage.NewSQLiteStore(*dbPath)
	if err != nil {
		log.Fatalf("Failed to initialize store: %v", err)
	}
	defer store.Close()

	// Инициализация обработчиков
	h := handlers.NewHandler(store)

	// Роутинг
	mux := http.NewServeMux()

	// Открытые маршруты
	mux.HandleFunc("/health", h.HealthHandler)
	mux.HandleFunc("/users", h.RegisterHandler)

	// Защищённые маршруты - оборачиваем в middleware цепочку
	protected := http.NewServeMux()
	protected.HandleFunc("/me/availability", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			h.PutAvailabilityHandler(w, r)
		case http.MethodGet:
			h.GetAvailabilitiesHandler(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	protected.HandleFunc("/me/busy", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			h.PostBusyBlockHandler(w, r)
		case http.MethodGet:
			h.GetBusyBlocksHandler(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	protected.HandleFunc("/me/busy/", h.DeleteBusyBlockHandler)

	protected.HandleFunc("/tasks", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			h.PostTaskHandler(w, r)
		case http.MethodGet:
			h.GetTasksHandler(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	protected.HandleFunc("/tasks/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/tasks/" {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		// Проверяем /tasks/{id}/log
		if len(path) > 10 && path[len(path)-4:] == "/log" {
			h.LogTaskTimeHandler(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			h.GetTaskHandler(w, r)
		case http.MethodPut:
			h.PutTaskHandler(w, r)
		case http.MethodDelete:
			h.DeleteTaskHandler(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	protected.HandleFunc("/plan/rebuild", h.RebuildPlanHandler)
	protected.HandleFunc("/plan", h.GetPlanHandler)
	protected.HandleFunc("/today", h.GetTodayHandler)
	protected.HandleFunc("/plan.csv", h.GetPlanCSVHandler)

	protected.HandleFunc("/groups", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			h.CreateGroupHandler(w, r)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	protected.HandleFunc("/groups/join", h.JoinGroupHandler)
	protected.HandleFunc("/groups/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			h.CommonFreeHandler(w, r)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Применяем middleware цепочку к защищённым маршрутам
	mux.Handle("/me/", middleware.MiddlewareChain(store, protected))
	mux.Handle("/tasks", middleware.MiddlewareChain(store, protected))
	mux.Handle("/tasks/", middleware.MiddlewareChain(store, protected))
	mux.Handle("/plan", middleware.MiddlewareChain(store, protected))
	mux.Handle("/plan/", middleware.MiddlewareChain(store, protected))
	mux.Handle("/today", middleware.MiddlewareChain(store, protected))
	mux.Handle("/groups", middleware.MiddlewareChain(store, protected))
	mux.Handle("/groups/", middleware.MiddlewareChain(store, protected))

	// HTTP сервер
	server := &http.Server{
		Addr:         ":" + *port,
		Handler:      mux,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown
	go func() {
		log.Printf("Server starting on port %s", *port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	// Ждём сигнал завершения
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exited")
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}