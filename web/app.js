(() => {
  const loginView = document.getElementById("loginView");
  const appShell = document.getElementById("appShell");
  const playerBar = document.getElementById("playerBar");
  const loginForm = document.getElementById("loginForm");
  const loginError = document.getElementById("loginError");
  const loginBtn = document.getElementById("loginBtn");

  const sidebar = document.getElementById("sidebar");
  const sidebarToggle = document.getElementById("sidebarToggle");
  const navItems = Array.from(document.querySelectorAll(".nav-item[data-view]"));
  const views = Array.from(document.querySelectorAll(".view"));

  const topVersion = document.getElementById("topVersion");
  const sidebarVersion = document.getElementById("sidebarVersion");
  const userPill = document.getElementById("userPill");
  const logoutBtn = document.getElementById("logoutBtn");
  const topRefreshBtn = document.getElementById("topRefreshBtn");
  const topBackupBtn = document.getElementById("topBackupBtn");
  const topCleanupBtn = document.getElementById("topCleanupBtn");
  const topUpdateBtn = document.getElementById("topUpdateBtn");

  const updateBanner = document.getElementById("updateBanner");
  const updateText = document.getElementById("updateText");
  const updateNotesLink = document.getElementById("updateNotesLink");
  const applyUpdateBtn = document.getElementById("applyUpdateBtn");
  const updateStatusText = document.getElementById("updateStatusText");
  const checkUpdateBtn = document.getElementById("checkUpdateBtn");

  const credsForm = document.getElementById("credsForm");
  const saveCredsBtn = document.getElementById("saveCredsBtn");
  const newUsernameInput = document.getElementById("newUsername");
  const currentPasswordInput = document.getElementById("currentPassword");
  const newPasswordInput = document.getElementById("newPassword");
  const apiKeyDisplay = document.getElementById("apiKeyDisplay");
  const copyKeyBtn = document.getElementById("copyKeyBtn");
  const rotateKeyBtn = document.getElementById("rotateKeyBtn");
  const backupBtn = document.getElementById("backupBtn");
  const restoreFile = document.getElementById("restoreFile");
  const cleanupBtn = document.getElementById("cleanupBtn");
  const cacheSummary = document.getElementById("cacheSummary");
  const audioQualitySelect = document.getElementById("audioQualitySelect");
  const saveQualityBtn = document.getElementById("saveQualityBtn");

  const uploadForm = document.getElementById("uploadForm");
  const uploadBtn = document.getElementById("uploadBtn");
  const downloadForm = document.getElementById("downloadForm");
  const dlBtn = document.getElementById("dlBtn");
  const jobsList = document.getElementById("jobsList");

  const searchInput = document.getElementById("searchInput");
  const sortSelect = document.getElementById("sortSelect");
  const tracksTbody = document.getElementById("tracksTbody");
  const libSummary = document.getElementById("libSummary");

  const addClientForm = document.getElementById("addClientForm");
  const newClientName = document.getElementById("newClientName");
  const clientsTbody = document.getElementById("clientsTbody");
  const logsOutput = document.getElementById("logsOutput");
  const logFilterInput = document.getElementById("logFilterInput");
  const logAutoRefresh = document.getElementById("logAutoRefresh");
  const refreshLogsBtn = document.getElementById("refreshLogsBtn");
  const clearLogsBtn = document.getElementById("clearLogsBtn");

  const audioEl = document.getElementById("audioEl");
  const nowTitle = document.getElementById("nowTitle");
  const nowArtist = document.getElementById("nowArtist");
  const toastEl = document.getElementById("toast");

  let allTracks = [];
  let allClients = [];
  let allLogs = [];
  let activeTrackId = null;
  let authenticated = false;
  let toastTimer = null;
  let latestHealth = null;

  function showToast(msg) {
    toastEl.textContent = msg;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (toastEl.hidden = true), 3400);
  }

  function formatBytes(bytes) {
    if (!bytes || bytes <= 0) return "0 B";
    const units = ["B", "KB", "MB", "GB", "TB"];
    const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
    return `${(bytes / Math.pow(1024, i)).toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
  }

  function formatUptime(sec) {
    if (!sec || sec <= 0) return "—";
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return `${d}d ${h}h`;
    if (h > 0) return `${h}h ${m}m`;
    return `${m}m ${sec % 60}s`;
  }

  function formatRelative(ms) {
    if (!ms) return "Never";
    const diff = Math.max(0, Date.now() - ms);
    const s = Math.floor(diff / 1000);
    if (s < 60) return "Just now";
    const m = Math.floor(s / 60);
    if (m < 60) return `${m}m ago`;
    const h = Math.floor(m / 60);
    if (h < 24) return `${h}h ago`;
    return `${Math.floor(h / 24)}d ago`;
  }

  function renderSparkline(svgId, values, maxVal, color) {
    const svg = document.getElementById(svgId);
    if (!svg) return;
    const vb = svg.getAttribute("viewBox").split(" ").map(Number);
    const w = vb[2];
    const h = vb[3];
    if (!values || values.length < 2) {
      svg.innerHTML = `<line x1="0" y1="${h - 2}" x2="${w}" y2="${h - 2}" stroke="${color}" stroke-opacity="0.35" stroke-width="1.5"/>`;
      return;
    }
    const peak = Math.max(maxVal || 1, ...values, 1);
    const step = w / Math.max(1, values.length - 1);
    const pts = values.map((v, i) => {
      const x = (i * step).toFixed(1);
      const y = (h - 3 - Math.min(1, v / peak) * (h - 8)).toFixed(1);
      return `${x},${y}`;
    });
    const areaPts = `0,${h} ${pts.join(" ")} ${w},${h}`;
    const gradId = `${svgId}_g`;
    svg.innerHTML = `
      <defs>
        <linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="${color}" stop-opacity="0.35"/>
          <stop offset="100%" stop-color="${color}" stop-opacity="0.02"/>
        </linearGradient>
      </defs>
      <polygon points="${areaPts}" fill="url(#${gradId})"/>
      <polyline points="${pts.join(" ")}" fill="none" stroke="${color}" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>
    `;
  }

  function switchView(name) {
    for (const btn of navItems) {
      btn.classList.toggle("active", btn.dataset.view === name);
    }
    for (const v of views) {
      v.hidden = v.id !== `view-${name}`;
    }
    window.location.hash = name;
  }

  sidebarToggle.onclick = () => sidebar.classList.toggle("collapsed");
  for (const btn of navItems) {
    btn.onclick = () => switchView(btn.dataset.view);
  }

  function showLogin(msg = "") {
    authenticated = false;
    loginView.hidden = false;
    appShell.hidden = true;
    playerBar.hidden = true;
    if (msg) {
      loginError.textContent = msg;
      loginError.hidden = false;
    } else {
      loginError.hidden = true;
    }
  }

  function showApp() {
    authenticated = true;
    loginView.hidden = true;
    appShell.hidden = false;
    playerBar.hidden = false;
    const initial = (window.location.hash || "#overview").slice(1);
    const valid = navItems.some((b) => b.dataset.view === initial);
    switchView(valid ? initial : "overview");
  }

  async function apiFetch(url, options = {}) {
    const res = await fetch(url, { credentials: "same-origin", ...options });
    if (res.status === 401 && url !== "/api/auth/login") {
      showLogin();
      throw new Error("Please sign in");
    }
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try {
        const d = await res.json();
        if (d.error) msg = d.error;
      } catch {
        // ignore
      }
      throw new Error(msg);
    }
    return res.json();
  }

  async function loadMe() {
    const me = await apiFetch("/api/auth/me");
    userPill.textContent = me.username;
    newUsernameInput.value = me.username;
    apiKeyDisplay.value = me.apiKey || "";
  }

  async function loadHealth() {
    try {
      const h = await apiFetch("/api/health");
      latestHealth = h;
      topVersion.textContent = `v${h.version}`;
      sidebarVersion.textContent = `v${h.version}`;
      document.getElementById("mTracks").textContent = String(h.trackCount);
      document.getElementById("mTracksSub").textContent = `${formatBytes(h.storageBytes)} used · ${h.playlistCount} playlists`;
      document.getElementById("mQueue").textContent = `${h.queuedJobs} jobs`;

      const maxBytes = (h.maxCacheGb || 35) * 1024 * 1024 * 1024;
      const pct = Math.min(100, (h.storageBytes / maxBytes) * 100);
      document.getElementById("mCacheBar").style.width = `${pct.toFixed(1)}%`;
      document.getElementById("mCachePolicy").textContent =
        h.maxAgeDays > 0 ? `${h.maxCacheGb} GB / ${h.maxAgeDays}d` : `${h.maxCacheGb} GB LRU`;
      cacheSummary.textContent = `Policy: ${h.maxCacheGb} GB LRU · TTL: ${h.maxAgeDays > 0 ? h.maxAgeDays + " days" : "Off"} · Pinned tracks (Liked & Playlists) are never evicted.`;

      const ytEl = document.getElementById("infoYtDlp");
      ytEl.textContent = h.ytDlpAvailable ? h.ytDlpVersion || "Ready" : "Missing";
      ytEl.style.color = h.ytDlpAvailable ? "#1db954" : "#f87171";

      const ffEl = document.getElementById("infoFfmpeg");
      ffEl.textContent = h.ffmpegAvailable ? h.ffmpegVersion || "Ready" : "Missing";
      ffEl.style.color = h.ffmpegAvailable ? "#1db954" : "#f87171";
    } catch {
      // ignore
    }
  }

  async function loadMetrics() {
    try {
      const m = await apiFetch("/api/metrics");
      document.getElementById("mCpu").textContent = `${m.cpuPercent.toFixed(1)}%`;
      document.getElementById("mCpuSub").textContent = `${m.cpuCores} core${m.cpuCores > 1 ? "s" : ""}`;
      renderSparkline("sparkCpu", m.cpuHistory, 100, "#3b82f6");

      document.getElementById("mRam").textContent = `${m.ramPercent.toFixed(1)}%`;
      document.getElementById("mRamSub").textContent =
        m.ramTotalBytes > 0 ? `${formatBytes(m.ramUsedBytes)} / ${formatBytes(m.ramTotalBytes)}` : "Linux metric";
      renderSparkline("sparkRam", m.ramHistory, 100, "#3b82f6");

      document.getElementById("mDisk").textContent = `${m.diskPercent.toFixed(1)}%`;
      document.getElementById("mDiskSub").textContent =
        m.diskTotalBytes > 0 ? `${formatBytes(m.diskUsedBytes)} / ${formatBytes(m.diskTotalBytes)}` : "Linux metric";
      document.getElementById("mDiskBar").style.width = `${Math.min(100, m.diskPercent)}%`;

      document.getElementById("mSpeed").textContent = `${formatBytes(m.streamSpeedBps)}/s`;
      document.getElementById("mActiveStreams").textContent = String(m.activeStreams);
      document.getElementById("mStreamedTotal").textContent = formatBytes(m.streamedBytes);
      renderSparkline("sparkSpeed", m.speedHistory, 50, "#3b82f6");

      document.getElementById("infoArch").textContent = `${m.goos}/${m.goarch}`;
      document.getElementById("infoProcRam").textContent = formatBytes(m.processRamBytes);
      document.getElementById("infoGoroutines").textContent = String(m.goroutines);
      document.getElementById("infoServerUp").textContent = formatUptime(m.serverUptimeSec);
      document.getElementById("infoOsUp").textContent = formatUptime(m.osUptimeSec);
    } catch {
      // ignore
    }
  }

  function renderTracks() {
    const q = searchInput.value.trim().toLowerCase();
    const sort = sortSelect.value;
    let list = q
      ? allTracks.filter(
          (t) =>
            (t.title || "").toLowerCase().includes(q) ||
            (t.artist || "").toLowerCase().includes(q) ||
            (t.album || "").toLowerCase().includes(q)
        )
      : [...allTracks];

    if (sort === "played") list.sort((a, b) => (b.lastPlayedAt || 0) - (a.lastPlayedAt || 0));
    else if (sort === "size") list.sort((a, b) => (b.sizeBytes || 0) - (a.sizeBytes || 0));
    else if (sort === "title") list.sort((a, b) => (a.title || "").localeCompare(b.title || ""));
    else list.sort((a, b) => (b.uploadedAt || 0) - (a.uploadedAt || 0));

    libSummary.textContent = `${list.length} of ${allTracks.length} tracks · ${formatBytes(list.reduce((s, t) => s + (t.sizeBytes || 0), 0))}`;

    if (list.length === 0) {
      tracksTbody.innerHTML = `<tr><td colspan="7" class="empty">No matching tracks found.</td></tr>`;
      return;
    }

    tracksTbody.innerHTML = "";
    for (const t of list) {
      const tr = document.createElement("tr");
      if (t.id === activeTrackId) tr.className = "active-row";

      const tdTrack = document.createElement("td");
      tdTrack.innerHTML = `<div class="track-title-cell"></div><div class="track-artist-cell"></div>`;
      tdTrack.querySelector(".track-title-cell").textContent = t.title || t.fileName;
      tdTrack.querySelector(".track-artist-cell").textContent = t.artist || "Unknown Artist";

      const tdAlbum = document.createElement("td");
      tdAlbum.textContent = t.album || "—";

      const tdQuality = document.createElement("td");
      const qRaw = (t.audioQuality || (t.ext === ".mp3" || t.ext === ".flac" || t.ext === ".wav" ? "max" : "high")).toLowerCase();
      const qLabel = qRaw === "max" ? "Max" : qRaw === "medium" ? "Medium" : qRaw === "low" ? "Low" : "High";
      const qClass = qRaw === "max" ? "badge-purple" : qRaw === "high" ? "badge-blue" : qRaw === "medium" ? "badge-green" : "badge-muted";
      tdQuality.innerHTML = `<span class="${qClass}">${qLabel}</span>`;
      if (t.bitrateKbps) {
        tdQuality.title = `${t.bitrateKbps} kbps (${(t.ext || "").replace(".", "").toUpperCase()})`;
      }

      const tdStatus = document.createElement("td");
      tdStatus.innerHTML = t.pinned
        ? `<span class="badge-green">Pinned</span>`
        : `<span class="badge-muted">Cached</span>`;

      const tdPlayed = document.createElement("td");
      tdPlayed.textContent = formatRelative(t.lastPlayedAt || t.uploadedAt);

      const tdSize = document.createElement("td");
      tdSize.className = "mono";
      tdSize.textContent = formatBytes(t.sizeBytes);

      const tdAct = document.createElement("td");
      tdAct.className = "right";
      const wrap = document.createElement("div");
      wrap.className = "actions-cell";

      const playBtn = document.createElement("button");
      playBtn.className = "btn btn-primary";
      playBtn.textContent = t.id === activeTrackId ? "Playing" : "Play";
      playBtn.onclick = () => playTrack(t);

      const delBtn = document.createElement("button");
      delBtn.className = "btn btn-danger";
      delBtn.textContent = "Delete";
      delBtn.onclick = () => deleteTrack(t.id, t.title);

      wrap.append(playBtn, delBtn);
      tdAct.append(wrap);

      tr.append(tdTrack, tdAlbum, tdQuality, tdStatus, tdPlayed, tdSize, tdAct);
      tracksTbody.appendChild(tr);
    }
  }

  let activeTrackObj = null;

  function sendTasteEvent(track, eventName) {
    if (!track || !track.id || !track.title || !track.artist) return;
    apiFetch("/api/taste/event", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        trackId: track.id,
        title: track.title,
        artist: track.artist,
        album: track.album || "",
        coverUrl: track.coverUrl || "",
        durationMs: track.durationMs || 0,
        event: eventName,
      }),
    }).catch(() => {});
  }

  audioEl.addEventListener("ended", () => {
    if (activeTrackObj) sendTasteEvent(activeTrackObj, "complete");
  });

  function playTrack(track) {
    activeTrackId = track.id;
    activeTrackObj = track;
    audioEl.src = track.streamUrl;
    nowTitle.textContent = track.title || track.fileName;
    nowArtist.textContent = track.artist || "Unknown Artist";
    audioEl.play().catch(() => {});
    sendTasteEvent(track, "play");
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
      // handled
    }
  }

  async function loadJobs() {
    try {
      const data = await apiFetch("/api/downloads");
      const jobs = (data.jobs || []).sort((a, b) => b.updatedAt - a.updatedAt).slice(0, 12);
      if (!jobs.length) {
        jobsList.innerHTML = `<div class="empty">No active or recent download jobs.</div>`;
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
        status.textContent = j.status === "downloading" ? `${Math.round(j.percent)}%` : j.status;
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
        if (force) showToast(`Up to date (v${st.currentVersion})`);
      }
    } catch {
      // ignore
    }
  }

  async function runCleanup() {
    try {
      const res = await apiFetch("/api/cache/cleanup", { method: "POST" });
      showToast(
        `Cleanup done: removed ${res.removedCount} tracks, freed ${formatBytes(res.freedBytes)} (${res.pinnedCount} pinned)`
      );
      await refreshAll();
    } catch (e) {
      showToast(`Cleanup failed: ${e.message}`);
    }
  }

  async function downloadBackup() {
    try {
      const res = await fetch("/api/backup", { credentials: "same-origin" });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `mazzi-backup-${new Date().toISOString().slice(0, 10)}.json`;
      a.click();
      URL.revokeObjectURL(url);
      showToast("Backup downloaded");
    } catch (e) {
      showToast(`Backup failed: ${e.message}`);
    }
  }

  async function loadClients() {
    try {
      const data = await apiFetch("/api/clients");
      allClients = data.clients || [];
      renderClients();
    } catch {
      // ignore
    }
  }

  function renderClients() {
    const enabledCount = allClients.filter((c) => c.enabled).length;
    const totalBytes = allClients.reduce((s, c) => s + (c.bytesUsed || 0), 0);
    document.getElementById("clTotal").textContent = String(allClients.length);
    document.getElementById("clEnabled").textContent = String(enabledCount);
    document.getElementById("clDisabled").textContent = String(allClients.length - enabledCount);
    document.getElementById("clTraffic").textContent = formatBytes(totalBytes);

    if (!allClients.length) {
      clientsTbody.innerHTML = `<tr><td colspan="6" class="empty">No device clients yet. Add one above to issue a scoped token.</td></tr>`;
      return;
    }
    clientsTbody.innerHTML = "";
    for (const c of allClients) {
      const tr = document.createElement("tr");

      const tdEn = document.createElement("td");
      const label = document.createElement("label");
      label.className = "switch";
      const chk = document.createElement("input");
      chk.type = "checkbox";
      chk.checked = Boolean(c.enabled);
      chk.onchange = async () => {
        try {
          await apiFetch(`/api/clients/${encodeURIComponent(c.id)}`, {
            method: "PATCH",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ enabled: chk.checked }),
          });
          showToast(`${c.name} ${chk.checked ? "enabled" : "disabled"}`);
          await loadClients();
        } catch (e) {
          chk.checked = !chk.checked;
          showToast(e.message);
        }
      };
      const slider = document.createElement("span");
      slider.className = "slider";
      label.append(chk, slider);
      tdEn.append(label);

      const tdName = document.createElement("td");
      tdName.innerHTML = `<div class="track-title-cell"></div><div class="track-artist-cell mono"></div>`;
      tdName.querySelector(".track-title-cell").textContent = c.name;
      tdName.querySelector(".track-artist-cell").textContent = c.id;

      const tdTok = document.createElement("td");
      tdTok.className = "mono";
      tdTok.textContent = c.token ? `${c.token.slice(0, 10)}…${c.token.slice(-4)}` : "—";

      const tdUsed = document.createElement("td");
      tdUsed.textContent = formatRelative(c.lastUsedAt);

      const tdTraffic = document.createElement("td");
      tdTraffic.className = "mono";
      tdTraffic.textContent = formatBytes(c.bytesUsed || 0);

      const tdAct = document.createElement("td");
      tdAct.className = "right";
      const wrap = document.createElement("div");
      wrap.className = "actions-cell";

      const inviteBtn = document.createElement("button");
      inviteBtn.className = "btn btn-primary";
      inviteBtn.textContent = "Copy Invite";
      inviteBtn.onclick = async () => {
        const payload = JSON.stringify({
          u: window.location.origin,
          t: c.token,
          n: c.name,
        });
        const encoded = btoa(unescape(encodeURIComponent(payload)))
          .replace(/\+/g, "-")
          .replace(/\//g, "_")
          .replace(/=+$/, "");
        const inviteCode = `mazzi:${encoded}`;
        try {
          await navigator.clipboard.writeText(inviteCode);
          showToast(`Invite code copied for ${c.name}`);
        } catch {
          showToast(inviteCode);
        }
      };

      const copyBtn = document.createElement("button");
      copyBtn.className = "btn btn-ghost";
      copyBtn.textContent = "Copy Token";
      copyBtn.onclick = async () => {
        try {
          await navigator.clipboard.writeText(c.token);
          showToast(`Copied token for ${c.name}`);
        } catch {
          showToast(c.token);
        }
      };
      wrap.appendChild(inviteBtn);

      const delBtn = document.createElement("button");
      delBtn.className = "btn btn-danger";
      delBtn.textContent = "Delete";
      delBtn.onclick = async () => {
        if (!confirm(`Delete client "${c.name}"?`)) return;
        try {
          await apiFetch(`/api/clients/${encodeURIComponent(c.id)}`, { method: "DELETE" });
          showToast(`Deleted "${c.name}"`);
          await loadClients();
        } catch (e) {
          showToast(e.message);
        }
      };

      wrap.append(copyBtn, delBtn);
      tdAct.append(wrap);
      tr.append(tdEn, tdName, tdTok, tdUsed, tdTraffic, tdAct);
      clientsTbody.appendChild(tr);
    }
  }

  async function loadLogs() {
    try {
      const data = await apiFetch("/api/logs");
      allLogs = data.lines || [];
      renderLogs();
    } catch {
      // ignore
    }
  }

  function renderLogs() {
    const q = logFilterInput.value.trim().toLowerCase();
    const lines = q
      ? allLogs.filter((l) => (l.message || "").toLowerCase().includes(q))
      : allLogs;
    if (!lines.length) {
      logsOutput.textContent = q ? "No matching log lines." : "No log entries yet.";
      return;
    }
    logsOutput.textContent = lines.map((l) => `[${l.time}] ${l.message}`).join("\n");
    logsOutput.scrollTop = logsOutput.scrollHeight;
  }

  async function loadSettings() {
    try {
      const s = await apiFetch("/api/settings");
      if (s && s.audioQuality && audioQualitySelect) {
        audioQualitySelect.value = s.audioQuality;
      }
    } catch {
      // ignore
    }
  }

  saveQualityBtn.onclick = async () => {
    saveQualityBtn.disabled = true;
    try {
      const saved = await apiFetch("/api/settings", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ audioQuality: audioQualitySelect.value }),
      });
      showToast(`Default quality saved: ${saved.audioQuality.toUpperCase()} (${saved.format.toUpperCase()} ${saved.bitrateKbps} kbps)`);
    } catch (err) {
      showToast(`Save failed: ${err.message}`);
    } finally {
      saveQualityBtn.disabled = false;
    }
  };

  async function refreshAll() {
    if (!authenticated) return;
    await Promise.all([loadHealth(), loadMetrics(), loadTracks(), loadJobs(), loadClients(), loadLogs(), loadSettings()]);
  }

  // Events
  loginForm.onsubmit = async (e) => {
    e.preventDefault();
    loginError.hidden = true;
    loginBtn.disabled = true;
    try {
      await apiFetch("/api/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          username: document.getElementById("loginUsername").value.trim(),
          password: document.getElementById("loginPassword").value,
        }),
      });
      document.getElementById("loginPassword").value = "";
      showApp();
      await loadMe();
      await refreshAll();
      void checkUpdates(false);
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

  topRefreshBtn.onclick = () => void refreshAll();
  topBackupBtn.onclick = () => void downloadBackup();
  backupBtn.onclick = () => void downloadBackup();
  topCleanupBtn.onclick = () => void runCleanup();
  cleanupBtn.onclick = () => void runCleanup();
  topUpdateBtn.onclick = () => void checkUpdates(true);
  checkUpdateBtn.onclick = () => void checkUpdates(true);
  searchInput.oninput = renderTracks;
  sortSelect.onchange = renderTracks;
  logFilterInput.oninput = renderLogs;
  refreshLogsBtn.onclick = () => void loadLogs();
  clearLogsBtn.onclick = async () => {
    try {
      await apiFetch("/api/logs", { method: "DELETE" });
      allLogs = [];
      renderLogs();
      showToast("Logs cleared");
    } catch (e) {
      showToast(e.message);
    }
  };

  addClientForm.onsubmit = async (e) => {
    e.preventDefault();
    const name = newClientName.value.trim();
    if (!name) return;
    try {
      const c = await apiFetch("/api/clients", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      });
      newClientName.value = "";
      showToast(`Created client "${c.name}"`);
      await loadClients();
    } catch (err) {
      showToast(`Create failed: ${err.message}`);
    }
  };

  applyUpdateBtn.onclick = async () => {
    if (!confirm("Install latest release and restart Mazzi Server?")) return;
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
      userPill.textContent = res.username;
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
    if (!confirm("Rotate API Key? Update Mazzi Desktop Settings after rotating.")) return;
    try {
      const res = await apiFetch("/api/auth/rotate-api-key", { method: "POST" });
      apiKeyDisplay.value = res.apiKey;
      showToast("API key rotated");
    } catch (err) {
      showToast(`Rotate failed: ${err.message}`);
    }
  };

  restoreFile.onchange = async () => {
    const file = restoreFile.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      const parsed = JSON.parse(text);
      const res = await apiFetch("/api/backup/restore", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ library: parsed.library || parsed }),
      });
      showToast(`Restored ${res.playlists} playlists & ${res.savedTracks} liked tracks`);
      await refreshAll();
    } catch (err) {
      showToast(`Restore failed: ${err.message}`);
    } finally {
      restoreFile.value = "";
    }
  };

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
      const saved = await apiFetch("/api/tracks/upload", { method: "POST", body: fd });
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

  // Live polling (metrics every 2s like 3x-ui, health/jobs every 4s)
  setInterval(() => {
    if (authenticated) void loadMetrics();
  }, 2000);
  setInterval(() => {
    if (authenticated) {
      void loadHealth();
      void loadJobs();
      if (logAutoRefresh.checked && !document.getElementById("view-logs").hidden) {
        void loadLogs();
      }
    }
  }, 4000);

  // Boot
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
