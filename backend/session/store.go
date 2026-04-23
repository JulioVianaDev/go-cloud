package session

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

// Store holds OAuth tokens keyed by session ID.
// For production, replace with Redis or a database.
type Store struct {
	mu     sync.RWMutex
	tokens map[string]*oauth2.Token
}

func NewStore() *Store {
	return &Store{tokens: make(map[string]*oauth2.Token)}
}

func (s *Store) Get(sessionID string) *oauth2.Token {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tokens[sessionID]
}

func (s *Store) Set(sessionID string, token *oauth2.Token) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[sessionID] = token
}

func (s *Store) Delete(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, sessionID)
}

// PendingStates maps OAuth state -> sessionID for CSRF protection.
var PendingStates sync.Map

// NewState creates a random state, stores it mapped to sessionID,
// and auto-expires it after 10 minutes.
func NewState(sessionID string) string {
	state := randomHex(16)
	PendingStates.Store(state, sessionID)

	go func() {
		time.Sleep(10 * time.Minute)
		PendingStates.Delete(state)
	}()

	return state
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
