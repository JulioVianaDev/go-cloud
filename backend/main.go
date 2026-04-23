package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

// ============================================================
// Architecture: Streaming Proxy with User OAuth2
//
// - User logs in via Google OAuth2 through the Go backend
// - Go stores only the OAuth token (tiny), never files
// - Upload:   Frontend -> io.Copy -> Google Drive  (~32KB memory)
// - Download: Google Drive -> io.Copy -> Frontend  (~32KB memory)
// - Delete:   Single API call, zero body
// - List:     JSON response, paginated
// ============================================================

// In-memory token store keyed by session ID.
// For production, use Redis or a database.
type tokenStore struct {
	mu     sync.RWMutex
	tokens map[string]*oauth2.Token
}

func (ts *tokenStore) Get(sessionID string) *oauth2.Token {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ts.tokens[sessionID]
}

func (ts *tokenStore) Set(sessionID string, token *oauth2.Token) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.tokens[sessionID] = token
}

func (ts *tokenStore) Delete(sessionID string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	delete(ts.tokens, sessionID)
}

var store = &tokenStore{tokens: make(map[string]*oauth2.Token)}

// Pending OAuth states map state -> sessionID
var pendingStates sync.Map

func main() {
	clientID := os.Getenv("GOOGLE_CLIENT_ID")
	clientSecret := os.Getenv("GOOGLE_CLIENT_SECRET")
	redirectURL := os.Getenv("GOOGLE_REDIRECT_URL")
	if redirectURL == "" {
		redirectURL = "http://localhost:8080/auth/callback"
	}

	if clientID == "" || clientSecret == "" {
		log.Fatal("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET are required.\n" +
			"Create OAuth2 credentials at: Google Cloud Console > APIs & Services > Credentials > OAuth 2.0 Client IDs")
	}

	oauthConfig := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURL,
		Scopes:       []string{drive.DriveScope},
		Endpoint:     google.Endpoint,
	}

	mux := http.NewServeMux()

	// -----------------------------------------------------------
	// CORS middleware
	// -----------------------------------------------------------
	handler := corsMiddleware(mux)

	// -----------------------------------------------------------
	// Health
	// -----------------------------------------------------------
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	// -----------------------------------------------------------
	// AUTH: Start OAuth2 login
	// GET /auth/login?session=XXX
	// Returns JSON with the Google consent URL
	// -----------------------------------------------------------
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.URL.Query().Get("session")
		if sessionID == "" {
			jsonError(w, "session is required", http.StatusBadRequest)
			return
		}

		state := randomHex(16)
		pendingStates.Store(state, sessionID)

		// Clean up state after 10 minutes
		go func() {
			time.Sleep(10 * time.Minute)
			pendingStates.Delete(state)
		}()

		url := oauthConfig.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce)
		jsonResp(w, map[string]string{"url": url})
	})

	// -----------------------------------------------------------
	// AUTH: OAuth2 callback from Google
	// GET /auth/callback?code=XXX&state=XXX
	// -----------------------------------------------------------
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")

		val, ok := pendingStates.LoadAndDelete(state)
		if !ok {
			http.Error(w, "Invalid or expired state", http.StatusBadRequest)
			return
		}
		sessionID := val.(string)

		token, err := oauthConfig.Exchange(context.Background(), code)
		if err != nil {
			http.Error(w, fmt.Sprintf("Token exchange failed: %v", err), http.StatusInternalServerError)
			return
		}

		store.Set(sessionID, token)
		log.Printf("User authenticated: session=%s", sessionID)

		// Show a simple page that tells the user to go back to the app
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!DOCTYPE html><html><body style="font-family:sans-serif;text-align:center;padding:60px">
			<h2>Login successful!</h2>
			<p>You can close this window and return to the app.</p>
			<script>window.close()</script>
		</body></html>`))
	})

	// -----------------------------------------------------------
	// AUTH: Check if session is authenticated
	// GET /auth/status?session=XXX
	// -----------------------------------------------------------
	mux.HandleFunc("GET /auth/status", func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.URL.Query().Get("session")
		token := store.Get(sessionID)
		if token == nil {
			jsonResp(w, map[string]any{"authenticated": false})
			return
		}
		jsonResp(w, map[string]any{"authenticated": true, "expiry": token.Expiry})
	})

	// -----------------------------------------------------------
	// AUTH: Logout
	// POST /auth/logout?session=XXX
	// -----------------------------------------------------------
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.URL.Query().Get("session")
		store.Delete(sessionID)
		jsonResp(w, map[string]string{"status": "logged out"})
	})

	// -----------------------------------------------------------
	// LIST FILES
	// GET /files?session=XXX&pageSize=20&pageToken=XXX&q=XXX
	// -----------------------------------------------------------
	mux.HandleFunc("GET /files", func(w http.ResponseWriter, r *http.Request) {
		srv, err := driveForSession(r, oauthConfig)
		if err != nil {
			jsonError(w, err.Error(), http.StatusUnauthorized)
			return
		}

		pageSize, _ := strconv.ParseInt(r.URL.Query().Get("pageSize"), 10, 64)
		if pageSize <= 0 || pageSize > 100 {
			pageSize = 20
		}

		query := r.URL.Query().Get("q")
		if query == "" {
			query = "trashed=false"
		}

		call := srv.Files.List().
			Q(query).
			PageSize(pageSize).
			Fields("nextPageToken, files(id, name, mimeType, size, createdTime, modifiedTime)")

		if pt := r.URL.Query().Get("pageToken"); pt != "" {
			call = call.PageToken(pt)
		}

		result, err := call.Do()
		if err != nil {
			jsonError(w, fmt.Sprintf("list failed: %v", err), http.StatusInternalServerError)
			return
		}

		jsonResp(w, map[string]any{
			"files":         result.Files,
			"nextPageToken": result.NextPageToken,
		})
	})

	// -----------------------------------------------------------
	// GET FILE (stream download)
	// GET /files/download?session=XXX&fileId=XXX
	// Memory: ~32KB regardless of file size
	// -----------------------------------------------------------
	mux.HandleFunc("GET /files/download", func(w http.ResponseWriter, r *http.Request) {
		srv, err := driveForSession(r, oauthConfig)
		if err != nil {
			jsonError(w, err.Error(), http.StatusUnauthorized)
			return
		}

		fileId := r.URL.Query().Get("fileId")
		if fileId == "" {
			jsonError(w, "fileId is required", http.StatusBadRequest)
			return
		}

		// Get metadata
		meta, err := srv.Files.Get(fileId).Fields("id, name, size, mimeType").Do()
		if err != nil {
			jsonError(w, fmt.Sprintf("file not found: %v", err), http.StatusNotFound)
			return
		}

		// Stream the file — returns io.ReadCloser, NOT the whole file
		resp, err := srv.Files.Get(fileId).Download()
		if err != nil {
			jsonError(w, fmt.Sprintf("download failed: %v", err), http.StatusInternalServerError)
			return
		}
		defer resp.Body.Close()

		w.Header().Set("Content-Type", meta.MimeType)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, meta.Name))
		if meta.Size > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
		}

		written, err := io.Copy(w, resp.Body)
		if err != nil {
			log.Printf("Stream error: %v", err)
			return
		}
		log.Printf("Streamed %d bytes: %s", written, meta.Name)
	})

	// -----------------------------------------------------------
	// UPLOAD FILE (stream upload)
	// POST /files/upload?session=XXX&name=XXX&folderId=XXX
	// Body: raw file bytes (Content-Type from request)
	// Memory: ~32KB — r.Body is piped directly to Google
	// -----------------------------------------------------------
	mux.HandleFunc("POST /files/upload", func(w http.ResponseWriter, r *http.Request) {
		srv, err := driveForSession(r, oauthConfig)
		if err != nil {
			jsonError(w, err.Error(), http.StatusUnauthorized)
			return
		}

		fileName := r.URL.Query().Get("name")
		if fileName == "" {
			fileName = "upload"
		}
		folderId := r.URL.Query().Get("folderId")

		fileMeta := &drive.File{Name: fileName}
		if folderId != "" {
			fileMeta.Parents = []string{folderId}
		}

		// r.Body is a stream — Media() reads from it in chunks.
		// The file is NEVER fully loaded into Go's memory.
		created, err := srv.Files.Create(fileMeta).
			Media(r.Body).
			Fields("id, name, size, mimeType, webViewLink").
			Do()
		if err != nil {
			jsonError(w, fmt.Sprintf("upload failed: %v", err), http.StatusInternalServerError)
			return
		}

		log.Printf("Uploaded: %s (%s)", created.Name, created.Id)
		jsonResp(w, map[string]string{
			"id":          created.Id,
			"name":        created.Name,
			"mimeType":    created.MimeType,
			"webViewLink": created.WebViewLink,
		})
	})

	// -----------------------------------------------------------
	// DELETE FILE
	// DELETE /files/delete?session=XXX&fileId=XXX
	// Memory: zero — just an API call
	// -----------------------------------------------------------
	mux.HandleFunc("DELETE /files/delete", func(w http.ResponseWriter, r *http.Request) {
		srv, err := driveForSession(r, oauthConfig)
		if err != nil {
			jsonError(w, err.Error(), http.StatusUnauthorized)
			return
		}

		fileId := r.URL.Query().Get("fileId")
		if fileId == "" {
			jsonError(w, "fileId is required", http.StatusBadRequest)
			return
		}

		if err := srv.Files.Delete(fileId).Do(); err != nil {
			jsonError(w, fmt.Sprintf("delete failed: %v", err), http.StatusInternalServerError)
			return
		}

		log.Printf("Deleted fileId=%s", fileId)
		jsonResp(w, map[string]string{"status": "deleted", "fileId": fileId})
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Google Drive Proxy listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, handler))
}

// driveForSession gets a Drive service for the authenticated user session.
func driveForSession(r *http.Request, config *oauth2.Config) (*drive.Service, error) {
	sessionID := r.URL.Query().Get("session")
	if sessionID == "" {
		return nil, fmt.Errorf("session is required")
	}

	token := store.Get(sessionID)
	if token == nil {
		return nil, fmt.Errorf("not authenticated — login first")
	}

	client := config.Client(context.Background(), token)
	srv, err := drive.NewService(context.Background(), option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("drive service failed: %v", err)
	}
	return srv, nil
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func jsonResp(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
