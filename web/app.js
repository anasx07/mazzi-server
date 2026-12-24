(() => {
  const loginView = document.getElementById("loginView");
  const appView = document.getElementById("appView");
  const playerBar = document.getElementById("playerBar");
  const loginForm = document.getElementById("loginForm");
  const loginError = document.getElementById("loginError");
  const loginBtn = document.getElementById("loginBtn");

  const userBadge = document.getElementById("userBadge");
  const versionBadge = document.getElementById("versionBadge");
  const accountBtn = document.getElementById("accountBtn");
  const refreshBtn = document.getElementById("refreshBtn");
  const logoutBtn = document.getElementById("logoutBtn");

  const accountModal = document.getElementById("accountModal");
  const closeAccountBtn = document.getElementById("closeAccountBtn");
  const credsForm = document.getElementById("credsForm");
  const saveCredsBtn = document.getElementById("saveCredsBtn");
  const newUsernameInput = document.getElementById("newUsername");
  const currentPasswordInput = document.getElementById("currentPassword");
  const newPasswordInput = document.getElementById("newPassword");
  const apiKeyDisplay = document.getElementById("apiKeyDisplay");
  const copyKeyBtn = document.getElementById("copyKeyBtn");
  const rotateKeyBtn = document.getElementById("rotateKeyBtn");
  const updateBanner = document.getElementById("updateBanner");
  const updateText = document.getElementById("updateText");
  const updateNotesLink = document.getElementById("updateNotesLink");
  const applyUpdateBtn = document.getElementById("applyUpdateBtn");
  const updateStatusText = document.getElementById("updateStatusText");
  const checkUpdateBtn = document.getElementById("checkUpdateBtn");

  const statTracks = document.getElementById("statTracks");
  const statStorage = document.getElementById("statStorage");
  const statYtDlp = document.getElementById("statYtDlp");
  const statFfmpeg = document.getElementById("statFfmpeg");
  const uploadForm = document.getElementById("uploadForm");
  const uploadBtn = document.getElementById("uploadBtn");
  const downloadForm = document.getElementById("downloadForm");
  const dlBtn = document.getElementById("dlBtn");
  const jobsList = document.getElementById("jobsList");
  const tracksList = document.getElementById("tracksList");
  const searchInput = document.getElementById("searchInput");
  const audioEl = document.getElementById("audioEl");
  const nowTitle = document.getElementById("nowTitle");
  const nowArtist = document.getElementById("nowArtist");
  const toastEl = document.getElementById("toast");

  let allTracks = [];
  let activeTrackId = null;
  let toastTimer = null;
  let authenticated = false;

  function showToast(msg) {
    toastEl.textContent = msg;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toastEl.hidden = true;
    }, 3200);
  }

  function formatBytes(bytes) {
    if (!bytes) return "0 B";
    const units = ["B", "KB", "MB", "GB", "TB"];
    const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
    return `${(bytes / Math.pow(1024, i)).toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
  }

  function showLogin(errMsg = "") {
    authenticated = false;
    loginView.hidden = false;
    appView.hidden = true;
    playerBar.hidden = true;
    accountModal.hidden = true;
    if (errMsg) {
      loginError.textContent = errMsg;
      loginError.hidden = false;
    } else {
      loginError.hidden = true;
    }
  }

  function showApp() {
    authenticated = true;
    loginView.hidden = true;
    appView.hidden = false;
    playerBar.hidden = false;
  }

  async function apiFetch(url, options = {}) {
    const res = await fetch(url, {
      credentials: "same-origin",
      ...options,
      headers: {
        ...(options.headers || {}),
      },
    });
    if (res.status === 401 && url !== "/api/auth/login") {
      showLogin();
      throw new Error("Please sign in");
    }
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try {
        const data = await res.json();
        if (data.error) msg = data.error;
      } catch {
        // ignore
      }
      throw new Error(msg);
    }
    return res.json();
  }

  async function loadMe() {
    const me = await apiFetch("/api/auth/me");
    userBadge.textContent = me.username;
    newUsernameInput.value = me.username;
    apiKeyDisplay.value = me.apiKey || "";
  }

  async function loadHealth() {
    try {
      const h = await apiFetch("/api/health");
      versionBadge.textContent = `v${h.version}`;
      statTracks.textContent = String(h.trackCount);
      statStorage.textContent = formatBytes(h.storageBytes);
      statYtDlp.textContent = h.ytDlpAvailable ? h.ytDlpVersion || "Ready" : "Missing";
      statYtDlp.style.color = h.ytDlpAvailable ? "#1db954" : "#f87171";
      statFfmpeg.textContent = h.ffmpegAvailable ? h.ffmpegVersion || "Ready" : "Missing";
      statFfmpeg.style.color = h.ffmpegAvailable ? "#1db954" : "#f87171";
    } catch {
      // ignore
    }
  }

  function renderTracks() {
    const q = searchInput.value.trim().toLowerCase();
    const filtered = q
      ? allTracks.filter(
          (t) =>
            (t.title || "").toLowerCase().includes(q) ||
            (t.artist || "").toLowerCase().includes(q) ||
            (t.album || "").toLowerCase().includes(q)
        )
      : allTracks;

    if (filtered.length === 0) {
      tracksList.innerHTML =
        '<div class="empty">No matching tracks found on the server.</div>';
      return;
    }

    tracksList.innerHTML = "";
    for (const t of filtered) {
      const row = document.createElement("div");
      row.className = `track-row${t.id === activeTrackId ? " active" : ""}`;

      const meta = document.createElement("div");
      meta.className = "track-meta";
      meta.innerHTML = `<div class="track-title"></div><div class="track-sub"></div>`;
      meta.querySelector(".track-title").textContent = t.title || t.fileName;
      meta.querySelector(".track-sub").textContent =
        `${t.artist || "Unknown Artist"}${t.album ? " · " + t.album : ""}`;

      const actions = document.createElement("div");
      actions.className = "track-actions";

      const size = document.createElement("span");
      size.className = "size-pill";
      size.textContent = formatBytes(t.sizeBytes);

      const playBtn = document.createElement("button");
      playBtn.className = "btn btn-play";
      playBtn.textContent = t.id === activeTrackId ? "Playing" : "Play";
      playBtn.onclick = () => playTrack(t);

      const delBtn = document.createElement("button");
      delBtn.className = "btn btn-danger";
      delBtn.textContent = "Delete";
      delBtn.onclick = () => deleteTrack(t.id, t.title);

      actions.append(size, playBtn, delBtn);
      row.append(meta, actions);
      tracksList.appendChild(row);
    }
  }

  function playTrack(track) {
    activeTrackId = track.id;
    audioEl.src = track.streamUrl;
    nowTitle.textContent = track.title || track.fileName;
    nowArtist.textContent = track.artist || "Unknown Artist";
    audioEl.play().catch(() => {});
    renderTracks();
  }

  async function deleteTrack(id, title) {
    if (!confirm(`Delete "${title}" from server?`)) return;
    try {
      await apiFetch(`/api/tracks/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (activeTrackId === id) {
        audioEl.pause();
        audioEl.removeAttribute("src");
        activeTrackId = null;
      }
      showToast(`Deleted "${title}"`);
      await refreshAll();
    } catch (e) {
      showToast(`Delete failed: ${e.message}`);
    }
  }

  async function loadTracks() {
    try {
      const data = await apiFetch("/api/tracks");
      allTracks = data.tracks || [];
      renderTracks();
    } catch {
      // handled by apiFetch
    }
  }

  async function loadJobs() {
    try {
      const data = await apiFetch("/api/downloads");
      const jobs = (data.jobs || []).sort((a, b) => b.updatedAt - a.updatedAt).slice(0, 8);
      if (!jobs.length) {
        jobsList.innerHTML = "";
        return;
      }
      jobsList.innerHTML = "";
      for (const j of jobs) {
        const el = document.createElement("div");
        el.className = "job-item";
        const label = document.createElement("span");
        label.textContent = `${j.artist ? j.artist + " - " : ""}${j.title || j.query || j.trackId}`;
        const status = document.createElement("span");
        status.className = `job-status${j.status === "error" ? " error" : ""}`;
        status.textContent =
          j.status === "downloading" ? `${Math.round(j.percent)}%` : j.status;
        status.title = j.message || "";
        el.append(label, status);
        jobsList.appendChild(el);
      }
    } catch {
      // ignore
    }
  }

  async function checkUpdates(force = false) {
    try {
      const st = await apiFetch(`/api/update/check${force ? "?force=1" : ""}`);
      if (!st.configured) {
        updateBanner.hidden = true;
        updateStatusText.textContent = `v${st.currentVersion} · Set MAZZI_GITHUB_REPO to enable auto-updates`;
        if (force) showToast("Set MAZZI_GITHUB_REPO in .env to enable updates");
        return;
      }
      if (st.error) {
        updateStatusText.textContent = `Update check error: ${st.error}`;
        if (force) showToast(st.error);
        return;
      }
      if (st.updateAvailable) {
        updateText.textContent = `New version v${st.latestVersion} available (current v${st.currentVersion})`;
        updateNotesLink.href = st.releaseUrl || "#";
        updateBanner.hidden = false;
        updateStatusText.textContent = `Update available: v${st.latestVersion}`;
        if (force) showToast(`Update available: v${st.latestVersion}`);
      } else {
        updateBanner.hidden = true;
        updateStatusText.textContent = `Up to date (v${st.currentVersion})`;
        if (force) showToast("Already on the latest version");
      }
    } catch {
      // ignore silent check failures
    }
  }

  checkUpdateBtn.onclick = async () => {
    checkUpdateBtn.disabled = true;
    await checkUpdates(true);
    checkUpdateBtn.disabled = false;
  };

  applyUpdateBtn.onclick = async () => {
    if (!confirm("Download and install the latest release? The server will restart automatically.")) {
      return;
    }
    applyUpdateBtn.disabled = true;
    applyUpdateBtn.textContent = "Updating...";
    try {
      const res = await apiFetch("/api/update/apply", { method: "POST" });
      showToast(`Updated to v${res.updatedTo} — restarting...`);
      setTimeout(() => window.location.reload(), 3500);
    } catch (err) {
      showToast(`Update failed: ${err.message}`);
      applyUpdateBtn.disabled = false;
      applyUpdateBtn.textContent = "Update Now";
    }
  };

  async function refreshAll() {
    if (!authenticated) return;
    await Promise.all([loadHealth(), loadTracks(), loadJobs()]);
  }

  loginForm.onsubmit = async (e) => {
    e.preventDefault();
    loginError.hidden = true;
    loginBtn.disabled = true;
    try {
      const username = document.getElementById("loginUsername").value.trim();
      const password = document.getElementById("loginPassword").value;
      await apiFetch("/api/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username, password }),
      });
      document.getElementById("loginPassword").value = "";
      showApp();
      await loadMe();
      await refreshAll();
      void checkUpdates(false);
      showToast("Signed in");
    } catch (err) {
      loginError.textContent = err.message;
      loginError.hidden = false;
    } finally {
      loginBtn.disabled = false;
    }
  };

  logoutBtn.onclick = async () => {
    try {
      await fetch("/api/auth/logout", { method: "POST", credentials: "same-origin" });
    } catch {
      // ignore
    }
    audioEl.pause();
    showLogin();
  };

  accountBtn.onclick = async () => {
    await loadMe().catch(() => {});
    accountModal.hidden = false;
  };
  closeAccountBtn.onclick = () => {
    accountModal.hidden = true;
  };
  accountModal.onclick = (e) => {
    if (e.target === accountModal) accountModal.hidden = true;
  };

  credsForm.onsubmit = async (e) => {
    e.preventDefault();
    saveCredsBtn.disabled = true;
    try {
      const res = await apiFetch("/api/auth/credentials", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          currentPassword: currentPasswordInput.value,
          newUsername: newUsernameInput.value.trim(),
          newPassword: newPasswordInput.value,
        }),
      });
      userBadge.textContent = res.username;
      currentPasswordInput.value = "";
      newPasswordInput.value = "";
      showToast("Login credentials updated!");
    } catch (err) {
      showToast(`Update failed: ${err.message}`);
    } finally {
      saveCredsBtn.disabled = false;
    }
  };

  copyKeyBtn.onclick = async () => {
    try {
      await navigator.clipboard.writeText(apiKeyDisplay.value);
      showToast("API key copied");
    } catch {
      apiKeyDisplay.select();
      document.execCommand("copy");
      showToast("API key copied");
    }
  };

  rotateKeyBtn.onclick = async () => {
    if (!confirm("Generate a new API Key? You will need to update Mazzi Desktop Settings.")) {
      return;
    }
    try {
      const res = await apiFetch("/api/auth/rotate-api-key", { method: "POST" });
      apiKeyDisplay.value = res.apiKey;
      showToast("API key rotated");
    } catch (err) {
      showToast(`Rotate failed: ${err.message}`);
    }
  };

  refreshBtn.onclick = () => void refreshAll();
  searchInput.oninput = renderTracks;

  uploadForm.onsubmit = async (e) => {
    e.preventDefault();
    const fileInput = document.getElementById("uploadFile");
    if (!fileInput.files.length) return;

    const fd = new FormData();
    fd.append("file", fileInput.files[0]);
    const title = document.getElementById("uploadTitle").value.trim();
    const artist = document.getElementById("uploadArtist").value.trim();
    if (title) fd.append("title", title);
    if (artist) fd.append("artist", artist);

    uploadBtn.disabled = true;
    uploadBtn.textContent = "Uploading...";
    try {
      const saved = await apiFetch("/api/tracks/upload", {
        method: "POST",
        body: fd,
      });
      showToast(`Uploaded "${saved.title}"`);
      uploadForm.reset();
      await refreshAll();
    } catch (err) {
      showToast(`Upload failed: ${err.message}`);
    } finally {
      uploadBtn.disabled = false;
      uploadBtn.textContent = "Upload to Server";
    }
  };

  downloadForm.onsubmit = async (e) => {
    e.preventDefault();
    const query = document.getElementById("dlQuery").value.trim();
    const artist = document.getElementById("dlArtist").value.trim();
    const title = document.getElementById("dlTitle").value.trim();
    if (!query) return;

    dlBtn.disabled = true;
    try {
      const job = await apiFetch("/api/download", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ query, artist, title }),
      });
      showToast(`Queued: ${job.message}`);
      downloadForm.reset();
      await loadJobs();
    } catch (err) {
      showToast(`Queue failed: ${err.message}`);
    } finally {
      dlBtn.disabled = false;
    }
  };

  setInterval(() => {
    if (authenticated) {
      void loadJobs();
      void loadHealth();
    }
  }, 4000);

  // Boot: check if session cookie is already valid.
  (async () => {
    try {
      await loadMe();
      showApp();
      await refreshAll();
      void checkUpdates(false);
    } catch {
      showLogin();
    }
  })();
})();
