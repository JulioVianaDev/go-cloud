package handler

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"

	"go-cloud-proxy/httputil"
	"go-cloud-proxy/session"

	"golang.org/x/oauth2"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

type Files struct {
	OAuth *oauth2.Config
	Store *session.Store
}

// List returns paginated files from Google Drive.
// GET /files?session=XXX&pageSize=20&pageToken=XXX&q=XXX
func (f *Files) List(w http.ResponseWriter, r *http.Request) {
	srv, err := f.driveService(r)
	if err != nil {
		httputil.JSONError(w, err.Error(), http.StatusUnauthorized)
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
		httputil.JSONError(w, fmt.Sprintf("list failed: %v", err), http.StatusInternalServerError)
		return
	}

	httputil.JSON(w, map[string]any{
		"files":         result.Files,
		"nextPageToken": result.NextPageToken,
	})
}

// Download streams a file from Google Drive with ETag caching.
// GET /files/download?session=XXX&fileId=XXX
// Memory: ~32KB regardless of file size.
func (f *Files) Download(w http.ResponseWriter, r *http.Request) {
	srv, err := f.driveService(r)
	if err != nil {
		httputil.JSONError(w, err.Error(), http.StatusUnauthorized)
		return
	}

	fileId := r.URL.Query().Get("fileId")
	if fileId == "" {
		httputil.JSONError(w, "fileId is required", http.StatusBadRequest)
		return
	}

	meta, err := srv.Files.Get(fileId).Fields("id, name, size, mimeType, md5Checksum, modifiedTime").Do()
	if err != nil {
		httputil.JSONError(w, fmt.Sprintf("file not found: %v", err), http.StatusNotFound)
		return
	}

	etag := buildETag(meta)

	// If client already has this version, return 304
	if etag != "" && r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, max-age=3600, must-revalidate")
		w.WriteHeader(http.StatusNotModified)
		log.Printf("304 Not Modified: %s (cache hit)", meta.Name)
		return
	}

	resp, err := srv.Files.Get(fileId).Download()
	if err != nil {
		httputil.JSONError(w, fmt.Sprintf("download failed: %v", err), http.StatusInternalServerError)
		return
	}
	defer resp.Body.Close()

	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600, must-revalidate")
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
}

// Upload streams a file to Google Drive.
// POST /files/upload?session=XXX&name=XXX&folderId=XXX
// Memory: ~32KB — r.Body is piped directly to Google.
func (f *Files) Upload(w http.ResponseWriter, r *http.Request) {
	srv, err := f.driveService(r)
	if err != nil {
		httputil.JSONError(w, err.Error(), http.StatusUnauthorized)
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

	created, err := srv.Files.Create(fileMeta).
		Media(r.Body).
		Fields("id, name, size, mimeType, webViewLink").
		Do()
	if err != nil {
		httputil.JSONError(w, fmt.Sprintf("upload failed: %v", err), http.StatusInternalServerError)
		return
	}

	log.Printf("Uploaded: %s (%s)", created.Name, created.Id)
	httputil.JSON(w, map[string]string{
		"id":          created.Id,
		"name":        created.Name,
		"mimeType":    created.MimeType,
		"webViewLink": created.WebViewLink,
	})
}

// Delete removes a file from Google Drive.
// DELETE /files/delete?session=XXX&fileId=XXX
func (f *Files) Delete(w http.ResponseWriter, r *http.Request) {
	srv, err := f.driveService(r)
	if err != nil {
		httputil.JSONError(w, err.Error(), http.StatusUnauthorized)
		return
	}

	fileId := r.URL.Query().Get("fileId")
	if fileId == "" {
		httputil.JSONError(w, "fileId is required", http.StatusBadRequest)
		return
	}

	if err := srv.Files.Delete(fileId).Do(); err != nil {
		httputil.JSONError(w, fmt.Sprintf("delete failed: %v", err), http.StatusInternalServerError)
		return
	}

	log.Printf("Deleted fileId=%s", fileId)
	httputil.JSON(w, map[string]string{"status": "deleted", "fileId": fileId})
}

// driveService builds a Google Drive client from the session token.
func (f *Files) driveService(r *http.Request) (*drive.Service, error) {
	sessionID := r.URL.Query().Get("session")
	if sessionID == "" {
		return nil, fmt.Errorf("session is required")
	}

	token := f.Store.Get(sessionID)
	if token == nil {
		return nil, fmt.Errorf("not authenticated — login first")
	}

	client := f.OAuth.Client(context.Background(), token)
	srv, err := drive.NewService(context.Background(), option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("drive service failed: %v", err)
	}
	return srv, nil
}

func buildETag(meta *drive.File) string {
	if meta.Md5Checksum != "" {
		return `"` + meta.Md5Checksum + `"`
	}
	if meta.ModifiedTime != "" {
		return `"` + meta.ModifiedTime + `"`
	}
	return ""
}
