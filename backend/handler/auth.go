package handler

import (
	"context"
	"fmt"
	"log"
	"net/http"

	"go-cloud-proxy/httputil"
	"go-cloud-proxy/session"

	"golang.org/x/oauth2"
)

type Auth struct {
	OAuth *oauth2.Config
	Store *session.Store
}

// Login starts the OAuth2 flow.
// GET /auth/login?session=XXX
func (a *Auth) Login(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session")
	if sessionID == "" {
		httputil.JSONError(w, "session is required", http.StatusBadRequest)
		return
	}

	state := session.NewState(sessionID)
	url := a.OAuth.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce)
	httputil.JSON(w, map[string]string{"url": url})
}

// Callback handles the OAuth2 redirect from Google.
// GET /auth/callback?code=XXX&state=XXX
func (a *Auth) Callback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")

	val, ok := session.PendingStates.LoadAndDelete(state)
	if !ok {
		http.Error(w, "Invalid or expired state", http.StatusBadRequest)
		return
	}
	sessionID := val.(string)

	token, err := a.OAuth.Exchange(context.Background(), code)
	if err != nil {
		http.Error(w, fmt.Sprintf("Token exchange failed: %v", err), http.StatusInternalServerError)
		return
	}

	a.Store.Set(sessionID, token)
	log.Printf("User authenticated: session=%s", sessionID)

	w.Header().Set("Content-Type", "text/html")
	w.Write([]byte(`<!DOCTYPE html><html><body style="font-family:sans-serif;text-align:center;padding:60px">
		<h2>Login successful!</h2>
		<p>You can close this window and return to the app.</p>
		<script>window.close()</script>
	</body></html>`))
}

// Status checks if a session is authenticated.
// GET /auth/status?session=XXX
func (a *Auth) Status(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session")
	token := a.Store.Get(sessionID)
	if token == nil {
		httputil.JSON(w, map[string]any{"authenticated": false})
		return
	}
	httputil.JSON(w, map[string]any{"authenticated": true, "expiry": token.Expiry})
}

// Logout removes the session token.
// POST /auth/logout?session=XXX
func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session")
	a.Store.Delete(sessionID)
	httputil.JSON(w, map[string]string{"status": "logged out"})
}
