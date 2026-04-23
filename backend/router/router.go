package router

import (
	"net/http"

	"go-cloud-proxy/handler"
	"go-cloud-proxy/middleware"
	"go-cloud-proxy/session"

	"golang.org/x/oauth2"
)

func New(oauthConfig *oauth2.Config, store *session.Store) http.Handler {
	mux := http.NewServeMux()

	auth := &handler.Auth{OAuth: oauthConfig, Store: store}
	files := &handler.Files{OAuth: oauthConfig, Store: store}

	// Health
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	// Auth
	mux.HandleFunc("GET /auth/login", auth.Login)
	mux.HandleFunc("GET /auth/callback", auth.Callback)
	mux.HandleFunc("GET /auth/status", auth.Status)
	mux.HandleFunc("POST /auth/logout", auth.Logout)

	// Files
	mux.HandleFunc("GET /files", files.List)
	mux.HandleFunc("GET /files/download", files.Download)
	mux.HandleFunc("POST /files/upload", files.Upload)
	mux.HandleFunc("DELETE /files/delete", files.Delete)

	return middleware.CORS(mux)
}
