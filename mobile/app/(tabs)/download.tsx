import { useState, useEffect, useCallback } from "react";
import {
  View,
  Text,
  TouchableOpacity,
  Alert,
  StyleSheet,
  Platform,
  FlatList,
  AppState,
} from "react-native";
import * as FileSystem from "expo-file-system";
import * as Sharing from "expo-sharing";
import * as WebBrowser from "expo-web-browser";

const API_URL = Platform.select({
  android: "http://10.0.2.2:9090",
  ios: "http://localhost:9090",
  default: "http://localhost:9090",
});

// Persistent session ID stored in a file so it survives app restarts
const SESSION_FILE = FileSystem.documentDirectory + "session_id.txt";

async function getSessionId(): Promise<string> {
  try {
    const existing = await FileSystem.readAsStringAsync(SESSION_FILE);
    if (existing) return existing;
  } catch {}
  const id = Math.random().toString(36).slice(2) + Date.now().toString(36);
  await FileSystem.writeAsStringAsync(SESSION_FILE, id);
  return id;
}

interface DriveFile {
  id: string;
  name: string;
  mimeType: string;
  size: string;
  modifiedTime: string;
}

export default function DownloadScreen() {
  const [sessionId, setSessionId] = useState("");
  const [authenticated, setAuthenticated] = useState(false);
  const [files, setFiles] = useState<DriveFile[]>([]);
  const [nextPageToken, setNextPageToken] = useState("");
  const [status, setStatus] = useState("");
  const [progress, setProgress] = useState(0);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    getSessionId().then(setSessionId);
  }, []);

  const checkAuth = useCallback(async () => {
    if (!sessionId) return;
    try {
      const res = await fetch(`${API_URL}/auth/status?session=${sessionId}`);
      const data = await res.json();
      setAuthenticated(data.authenticated);
      if (data.authenticated) loadFiles(sessionId);
    } catch {}
  }, [sessionId]);

  // Check auth on mount and when app returns to foreground (after OAuth)
  useEffect(() => {
    checkAuth();
    const sub = AppState.addEventListener("change", (state) => {
      if (state === "active") checkAuth();
    });
    return () => sub.remove();
  }, [checkAuth]);

  // ---- AUTH ----
  const handleLogin = async () => {
    try {
      const res = await fetch(`${API_URL}/auth/login?session=${sessionId}`);
      const data = await res.json();
      // Opens Google consent in an in-app browser
      await WebBrowser.openBrowserAsync(data.url);
      // When user comes back, checkAuth fires via AppState
    } catch (err: any) {
      Alert.alert("Login Error", err.message);
    }
  };

  const handleLogout = async () => {
    await fetch(`${API_URL}/auth/logout?session=${sessionId}`, { method: "POST" });
    setAuthenticated(false);
    setFiles([]);
    setStatus("");
  };

  // ---- LIST FILES ----
  const loadFiles = async (sid?: string, pageToken?: string) => {
    const s = sid || sessionId;
    setLoading(true);
    try {
      let url = `${API_URL}/files?session=${s}&pageSize=20`;
      if (pageToken) url += `&pageToken=${pageToken}`;

      const res = await fetch(url);
      const data = await res.json();

      if (data.error) {
        setStatus(data.error);
        return;
      }

      setFiles(pageToken ? [...files, ...(data.files || [])] : data.files || []);
      setNextPageToken(data.nextPageToken || "");
    } catch (err: any) {
      setStatus(err.message);
    } finally {
      setLoading(false);
    }
  };

  // ---- DOWNLOAD ----
  const handleDownload = async (fileId: string, fileName: string) => {
    setStatus(`Downloading ${fileName}...`);
    setProgress(0);

    try {
      const downloadResumable = FileSystem.createDownloadResumable(
        `${API_URL}/files/download?session=${sessionId}&fileId=${fileId}`,
        FileSystem.documentDirectory + fileName,
        {},
        (dp) => {
          if (dp.totalBytesExpectedToWrite > 0) {
            const pct = Math.round(
              (dp.totalBytesWritten / dp.totalBytesExpectedToWrite) * 100
            );
            setProgress(pct);
            setStatus(
              `${formatBytes(dp.totalBytesWritten)} / ${formatBytes(dp.totalBytesExpectedToWrite)} (${pct}%)`
            );
          } else {
            setStatus(`${formatBytes(dp.totalBytesWritten)} downloaded`);
          }
        }
      );

      const result = await downloadResumable.downloadAsync();
      if (!result) {
        setStatus("Download cancelled");
        return;
      }

      setProgress(100);
      setStatus(`Downloaded: ${fileName}`);

      if (await Sharing.isAvailableAsync()) {
        Alert.alert("Download Complete", "Open the file?", [
          { text: "No", style: "cancel" },
          { text: "Open", onPress: () => Sharing.shareAsync(result.uri) },
        ]);
      }
    } catch (err: any) {
      setStatus(`Error: ${err.message}`);
    }
  };

  // ---- UPLOAD ----
  const handleUpload = async () => {
    // expo-document-picker would be ideal, but to keep deps minimal
    // we use a simple file from the document directory as example.
    // In a real app, use expo-document-picker or expo-image-picker.
    Alert.alert(
      "Upload",
      "To upload, use expo-document-picker to select a file.\n\nFor this demo, we'll show how the API call works.",
      [{ text: "OK" }]
    );
  };

  // ---- DELETE ----
  const handleDelete = (fileId: string, fileName: string) => {
    Alert.alert("Delete", `Delete "${fileName}"?`, [
      { text: "Cancel", style: "cancel" },
      {
        text: "Delete",
        style: "destructive",
        onPress: async () => {
          try {
            const res = await fetch(
              `${API_URL}/files/delete?session=${sessionId}&fileId=${fileId}`,
              { method: "DELETE" }
            );
            const data = await res.json();
            if (data.error) {
              setStatus(`Error: ${data.error}`);
              return;
            }
            setStatus(`Deleted: ${fileName}`);
            setFiles(files.filter((f) => f.id !== fileId));
          } catch (err: any) {
            setStatus(`Error: ${err.message}`);
          }
        },
      },
    ]);
  };

  // ---- NOT LOGGED IN ----
  if (!authenticated) {
    return (
      <View style={styles.centerContainer}>
        <Text style={styles.title}>Google Drive</Text>
        <Text style={styles.subtitle}>
          Connect your Google Workspace account
        </Text>
        <TouchableOpacity style={styles.loginBtn} onPress={handleLogin}>
          <Text style={styles.loginBtnText}>Login with Google</Text>
        </TouchableOpacity>
      </View>
    );
  }

  // ---- LOGGED IN ----
  const renderFile = ({ item }: { item: DriveFile }) => {
    const isGoogleDoc = item.mimeType.startsWith("application/vnd.google-apps.");
    return (
      <View style={styles.fileRow}>
        <View style={{ flex: 1 }}>
          <Text style={styles.fileName} numberOfLines={1}>
            {item.name}
          </Text>
          <Text style={styles.fileMeta}>
            {item.size ? formatBytes(Number(item.size)) : "Google Doc"} ·{" "}
            {new Date(item.modifiedTime).toLocaleDateString()}
          </Text>
        </View>
        <View style={{ flexDirection: "row", gap: 6 }}>
          {!isGoogleDoc && (
            <TouchableOpacity
              style={styles.dlBtn}
              onPress={() => handleDownload(item.id, item.name)}
            >
              <Text style={styles.btnText}>DL</Text>
            </TouchableOpacity>
          )}
          <TouchableOpacity
            style={styles.delBtn}
            onPress={() => handleDelete(item.id, item.name)}
          >
            <Text style={styles.btnText}>DEL</Text>
          </TouchableOpacity>
        </View>
      </View>
    );
  };

  return (
    <View style={styles.container}>
      <View style={styles.header}>
        <Text style={styles.title}>Drive Files</Text>
        <View style={{ flexDirection: "row", gap: 8 }}>
          <TouchableOpacity style={styles.uploadBtn} onPress={handleUpload}>
            <Text style={styles.btnText}>Upload</Text>
          </TouchableOpacity>
          <TouchableOpacity style={styles.logoutBtn} onPress={handleLogout}>
            <Text style={styles.btnText}>Logout</Text>
          </TouchableOpacity>
        </View>
      </View>

      {status ? <Text style={styles.status}>{status}</Text> : null}

      {progress > 0 && progress < 100 && (
        <View style={styles.progressBar}>
          <View style={[styles.progressFill, { width: `${progress}%` }]} />
        </View>
      )}

      <FlatList
        data={files}
        keyExtractor={(item) => item.id}
        renderItem={renderFile}
        onRefresh={() => loadFiles()}
        refreshing={loading}
        ListEmptyComponent={
          !loading ? (
            <Text style={{ textAlign: "center", padding: 40, color: "#999" }}>
              No files found
            </Text>
          ) : null
        }
        ListFooterComponent={
          nextPageToken ? (
            <TouchableOpacity
              style={styles.loadMoreBtn}
              onPress={() => loadFiles(undefined, nextPageToken)}
            >
              <Text style={{ color: "#2196f3" }}>Load More</Text>
            </TouchableOpacity>
          ) : null
        }
      />
    </View>
  );
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024)
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    backgroundColor: "#fff",
    paddingTop: 60,
  },
  centerContainer: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    backgroundColor: "#fff",
    padding: 24,
  },
  header: {
    flexDirection: "row",
    justifyContent: "space-between",
    alignItems: "center",
    paddingHorizontal: 16,
    paddingBottom: 12,
    borderBottomWidth: 1,
    borderBottomColor: "#eee",
  },
  title: {
    fontSize: 22,
    fontWeight: "bold",
  },
  subtitle: {
    fontSize: 14,
    color: "#666",
    marginBottom: 24,
  },
  status: {
    fontSize: 12,
    color: "#666",
    paddingHorizontal: 16,
    paddingVertical: 6,
  },
  loginBtn: {
    backgroundColor: "#4285f4",
    paddingHorizontal: 24,
    paddingVertical: 14,
    borderRadius: 8,
  },
  loginBtnText: {
    color: "#fff",
    fontSize: 16,
    fontWeight: "600",
  },
  logoutBtn: {
    backgroundColor: "#f44336",
    paddingHorizontal: 12,
    paddingVertical: 8,
    borderRadius: 6,
  },
  uploadBtn: {
    backgroundColor: "#4caf50",
    paddingHorizontal: 12,
    paddingVertical: 8,
    borderRadius: 6,
  },
  fileRow: {
    flexDirection: "row",
    alignItems: "center",
    paddingHorizontal: 16,
    paddingVertical: 12,
    borderBottomWidth: 1,
    borderBottomColor: "#f0f0f0",
  },
  fileName: {
    fontSize: 14,
    fontWeight: "500",
  },
  fileMeta: {
    fontSize: 11,
    color: "#999",
    marginTop: 2,
  },
  dlBtn: {
    backgroundColor: "#2196f3",
    paddingHorizontal: 10,
    paddingVertical: 6,
    borderRadius: 4,
  },
  delBtn: {
    backgroundColor: "#f44336",
    paddingHorizontal: 10,
    paddingVertical: 6,
    borderRadius: 4,
  },
  btnText: {
    color: "#fff",
    fontSize: 12,
    fontWeight: "600",
  },
  progressBar: {
    height: 6,
    backgroundColor: "#eee",
    marginHorizontal: 16,
    borderRadius: 3,
    overflow: "hidden",
    marginBottom: 4,
  },
  progressFill: {
    height: "100%",
    backgroundColor: "#4caf50",
  },
  loadMoreBtn: {
    alignItems: "center",
    padding: 16,
  },
});
