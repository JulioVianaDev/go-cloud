import { useState, useEffect, useRef, useCallback } from "react";

const API_URL = "http://localhost:9090";

// Generate a persistent session ID per browser tab
function getSessionId(): string {
  let id = sessionStorage.getItem("driveSession");
  if (!id) {
    id = crypto.randomUUID();
    sessionStorage.setItem("driveSession", id);
  }
  return id;
}

interface DriveFile {
  id: string;
  name: string;
  mimeType: string;
  size: string;
  createdTime: string;
  modifiedTime: string;
}

export function GoogleDriveDownload() {
  const sessionId = useRef(getSessionId()).current;
  const [authenticated, setAuthenticated] = useState(false);
  const [files, setFiles] = useState<DriveFile[]>([]);
  const [nextPageToken, setNextPageToken] = useState("");
  const [status, setStatus] = useState("");
  const [progress, setProgress] = useState(0);
  const [loading, setLoading] = useState(false);

  // Check auth status on mount and when window regains focus (after OAuth redirect)
  const checkAuth = useCallback(async () => {
    try {
      const res = await fetch(`${API_URL}/auth/status?session=${sessionId}`);
      const data = await res.json();
      setAuthenticated(data.authenticated);
      if (data.authenticated) {
        loadFiles();
      }
    } catch {
      setAuthenticated(false);
    }
  }, [sessionId]);

  useEffect(() => {
    checkAuth();
    const onFocus = () => checkAuth();
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [checkAuth]);

  // ---- AUTH ----
  const handleLogin = async () => {
    const res = await fetch(`${API_URL}/auth/login?session=${sessionId}`);
    const data = await res.json();
    // Open Google consent in a new tab — user logs in, callback stores token,
    // when they come back this tab re-checks auth on focus
    window.open(data.url, "_blank");
  };

  const handleLogout = async () => {
    await fetch(`${API_URL}/auth/logout?session=${sessionId}`, { method: "POST" });
    setAuthenticated(false);
    setFiles([]);
  };

  // ---- LIST FILES ----
  const loadFiles = async (pageToken?: string) => {
    setLoading(true);
    try {
      const url = new URL(`${API_URL}/files`);
      url.searchParams.set("session", sessionId);
      url.searchParams.set("pageSize", "20");
      if (pageToken) url.searchParams.set("pageToken", pageToken);

      const res = await fetch(url.toString());
      const data = await res.json();

      if (data.error) {
        setStatus(`Error: ${data.error}`);
        return;
      }

      setFiles(pageToken ? [...files, ...data.files] : data.files || []);
      setNextPageToken(data.nextPageToken || "");
    } catch (err: any) {
      setStatus(`Error: ${err.message}`);
    } finally {
      setLoading(false);
    }
  };

  // ---- DOWNLOAD ----
  const handleDownload = async (fileId: string, name: string) => {
    setStatus("Starting download...");
    setProgress(0);

    const response = await fetch(
      `${API_URL}/files/download?session=${sessionId}&fileId=${fileId}`
    );
    if (!response.ok) {
      const err = await response.json();
      setStatus(`Error: ${err.error}`);
      return;
    }

    const contentLength = Number(response.headers.get("Content-Length") || 0);
    const contentType = response.headers.get("Content-Type") || "application/octet-stream";
    const fileName = name;

    const reader = response.body!.getReader();
    const chunks: Uint8Array[] = [];
    let received = 0;

    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      chunks.push(value);
      received += value.length;
      if (contentLength > 0) {
        const pct = Math.round((received / contentLength) * 100);
        setProgress(pct);
        setStatus(
          `Downloading... ${formatBytes(received)} / ${formatBytes(contentLength)} (${pct}%)`
        );
      } else {
        setStatus(`Downloading... ${formatBytes(received)}`);
      }
    }

    const blob = new Blob(chunks, { type: contentType });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = fileName;
    a.click();
    URL.revokeObjectURL(url);

    setProgress(100);
    setStatus(`Done! Downloaded ${formatBytes(received)}`);
  };

  // ---- UPLOAD ----
  const handleUpload = async () => {
    const input = document.createElement("input");
    input.type = "file";
    input.onchange = async () => {
      const file = input.files?.[0];
      if (!file) return;

      setStatus(`Uploading ${file.name}...`);
      setProgress(0);

      try {
        const res = await fetch(
          `${API_URL}/files/upload?session=${sessionId}&name=${encodeURIComponent(file.name)}`,
          {
            method: "POST",
            body: file, // Browser streams the file body — same proxy pattern
          }
        );
        const data = await res.json();

        if (data.error) {
          setStatus(`Upload error: ${data.error}`);
          return;
        }

        setStatus(`Uploaded: ${data.name} (${data.id})`);
        setProgress(100);
        loadFiles(); // Refresh the list
      } catch (err: any) {
        setStatus(`Upload error: ${err.message}`);
      }
    };
    input.click();
  };

  // ---- DELETE ----
  const handleDelete = async (fileId: string, fileName: string) => {
    if (!confirm(`Delete "${fileName}"?`)) return;

    try {
      const res = await fetch(
        `${API_URL}/files/delete?session=${sessionId}&fileId=${fileId}`,
        { method: "DELETE" }
      );
      const data = await res.json();
      if (data.error) {
        setStatus(`Delete error: ${data.error}`);
        return;
      }
      setStatus(`Deleted: ${fileName}`);
      setFiles(files.filter((f) => f.id !== fileId));
    } catch (err: any) {
      setStatus(`Delete error: ${err.message}`);
    }
  };

  // ---- NOT LOGGED IN ----
  if (!authenticated) {
    return (
      <div style={styles.container}>
        <h2>Google Drive Proxy</h2>
        <p>Connect your Google Workspace account to manage files.</p>
        <button onClick={handleLogin} style={styles.loginBtn}>
          Login with Google
        </button>
      </div>
    );
  }

  // ---- LOGGED IN ----
  return (
    <div style={styles.container}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <h2>Google Drive Files</h2>
        <div style={{ display: "flex", gap: 8 }}>
          <button onClick={handleUpload} style={styles.uploadBtn}>
            Upload File
          </button>
          <button onClick={handleLogout} style={styles.logoutBtn}>
            Logout
          </button>
        </div>
      </div>

      {status && <p style={{ color: "#666", fontSize: 14 }}>{status}</p>}

      {progress > 0 && progress < 100 && (
        <div style={styles.progressBg}>
          <div style={{ ...styles.progressFill, width: `${progress}%` }} />
        </div>
      )}

      <table style={{ width: "100%", borderCollapse: "collapse", marginTop: 16 }}>
        <thead>
          <tr style={{ borderBottom: "2px solid #ddd", textAlign: "left" }}>
            <th style={{ padding: 8 }}>Name</th>
            <th style={{ padding: 8 }}>Type</th>
            <th style={{ padding: 8 }}>Size</th>
            <th style={{ padding: 8 }}>Modified</th>
            <th style={{ padding: 8 }}>Actions</th>
          </tr>
        </thead>
        <tbody>
          {files.map((file) => (
            <tr key={file.id} style={{ borderBottom: "1px solid #eee" }}>
              <td style={{ padding: 8 }}>{file.name}</td>
              <td style={{ padding: 8, fontSize: 12, color: "#888" }}>{file.mimeType}</td>
              <td style={{ padding: 8 }}>{file.size ? formatBytes(Number(file.size)) : "-"}</td>
              <td style={{ padding: 8, fontSize: 12 }}>
                {new Date(file.modifiedTime).toLocaleDateString()}
              </td>
              <td style={{ padding: 8 }}>
                <div style={{ display: "flex", gap: 4 }}>
                  {!file.mimeType.startsWith("application/vnd.google-apps.") && (
                    <button
                      onClick={() => handleDownload(file.id, file.name)}
                      style={styles.actionBtn}
                    >
                      Download
                    </button>
                  )}
                  <button
                    onClick={() => handleDelete(file.id, file.name)}
                    style={styles.deleteBtn}
                  >
                    Delete
                  </button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      {loading && <p>Loading...</p>}

      {nextPageToken && !loading && (
        <button onClick={() => loadFiles(nextPageToken)} style={{ marginTop: 16 }}>
          Load More
        </button>
      )}

      {!loading && files.length === 0 && <p>No files found.</p>}
    </div>
  );
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

const styles: Record<string, React.CSSProperties> = {
  container: {
    padding: 24,
    maxWidth: 900,
    margin: "0 auto",
    fontFamily: "system-ui, sans-serif",
  },
  loginBtn: {
    padding: "12px 24px",
    fontSize: 16,
    background: "#4285f4",
    color: "#fff",
    border: "none",
    borderRadius: 6,
    cursor: "pointer",
  },
  logoutBtn: {
    padding: "8px 16px",
    background: "#f44336",
    color: "#fff",
    border: "none",
    borderRadius: 6,
    cursor: "pointer",
  },
  uploadBtn: {
    padding: "8px 16px",
    background: "#4caf50",
    color: "#fff",
    border: "none",
    borderRadius: 6,
    cursor: "pointer",
  },
  actionBtn: {
    padding: "4px 10px",
    fontSize: 12,
    background: "#2196f3",
    color: "#fff",
    border: "none",
    borderRadius: 4,
    cursor: "pointer",
  },
  deleteBtn: {
    padding: "4px 10px",
    fontSize: 12,
    background: "#f44336",
    color: "#fff",
    border: "none",
    borderRadius: 4,
    cursor: "pointer",
  },
  progressBg: {
    background: "#eee",
    borderRadius: 4,
    overflow: "hidden" as const,
    marginBottom: 8,
  },
  progressFill: {
    height: 20,
    background: "#4caf50",
    transition: "width 0.2s",
  },
};
