package main

import (
	"log"
	"net/http"
	"os"

	"go-cloud-proxy/router"
	"go-cloud-proxy/session"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
)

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

	store := session.NewStore()
	handler := router.New(oauthConfig, store)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Google Drive Proxy listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, handler))
}
