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
  const infoServerIp = document.getElementById("infoServerIp");
  const toggleIpBtn = document.getElementById("toggleIpBtn");
  let ipRevealed = false;
  let latestServerIp = "";

  function maskIp(ip) {
    return ip ? "•••.•••.•••.•••" : "—";
  }

  function renderServerIp() {
    if (!infoServerIp) return;
    infoServerIp.textContent = ipRevealed
      ? latestServerIp || "Unavailable"
      : maskIp(latestServerIp || "masked");
    if (toggleIpBtn) {
      toggleIpBtn.textContent = ipRevealed ? "Hide IP" : "Show IP";
      toggleIpBtn.classList.toggle("btn-ip-shown", ipRevealed);
    }
  }

  if (toggleIpBtn) {
    toggleIpBtn.onclick = () => {
      ipRevealed = !ipRevealed;
      renderServerIp();
      if (authenticated) void loadClients();
    };
  }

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
  const toggleKeyBtn = document.getElementById("toggleKeyBtn");
  const copyKeyBtn = document.getElementById("copyKeyBtn");
  const rotateKeyBtn = document.getElementById("rotateKeyBtn");
  let apiKeyRevealed = false;

  if (toggleKeyBtn && apiKeyDisplay) {
    toggleKeyBtn.onclick = () => {
      apiKeyRevealed = !apiKeyRevealed;
      apiKeyDisplay.type = apiKeyRevealed ? "text" : "password";
      toggleKeyBtn.textContent = apiKeyRevealed ? "Hide" : "Show";
      toggleKeyBtn.classList.toggle("btn-ip-shown", apiKeyRevealed);
    };
  }
  const backupBtn = document.getElementById("backupBtn");
  const restoreFile = document.getElementById("restoreFile");
  const cleanupBtn = document.getElementById("cleanupBtn");
  const cacheSummary = document.getElementById("cacheSummary");
  const audioQualitySelect = document.getElementById("audioQualitySelect");
  const saveQualityBtn = document.getElementById("saveQualityBtn");
  const serverDownloadsToggle = document.getElementById("serverDownloadsToggle");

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
          <stop offset="0%" stop-color="${color}" stop-opacity="0.38"/>
          <stop offset="65%" stop-color="${color}" stop-opacity="0.10"/>
          <stop offset="100%" stop-color="${color}" stop-opacity="0.0"/>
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

  const reconnectBanner = document.getElementById("reconnectBanner");
  function setReconnecting(active) {
    if (reconnectBanner) reconnectBanner.hidden = !active;
  }

  async function apiFetch(url, options = {}) {
    let res;
    try {
      res = await fetch(url, { credentials: "same-origin", ...options });
    } catch (err) {
      setReconnecting(true);
      throw err;
    }
    if (res.status === 502 || res.status === 503 || res.status === 504) {
      // If Mazzi Server itself returned a structured JSON error (e.g. upstream Deezer 503),
      // surface that message without showing the false "server restarting" banner.
      const ct = res.headers.get("content-type") || "";
      if (ct.includes("application/json")) {
        setReconnecting(false);
        let msg = `HTTP ${res.status}`;
        try {
          const d = await res.json();
          if (d && d.error) msg = d.error;
        } catch {
          // ignore
        }
        throw new Error(msg);
      }
      setReconnecting(true);
      throw new Error(`HTTP ${res.status} (server restarting)`);
    }
    if (res.status === 401 && url !== "/api/auth/login") {
      setReconnecting(false);
      showLogin();
      throw new Error("Please sign in");
    }
    if (!res.ok) {
      setReconnecting(false);
      let msg = `HTTP ${res.status}`;
      try {
        const d = await res.json();
        if (d.error) msg = d.error;
      } catch {
        // ignore
      }
      throw new Error(msg);
    }
    setReconnecting(false);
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
      const ffEl = document.getElementById("infoFfmpeg");
      if (!h.serverDownloadsEnabled) {
        ytEl.textContent = "Disabled";
        ytEl.style.color = "#9ca3af";
        ffEl.textContent = "Disabled";
        ffEl.style.color = "#9ca3af";
      } else {
        ytEl.textContent = h.ytDlpAvailable ? h.ytDlpVersion || "Ready" : "Missing";
        ytEl.style.color = h.ytDlpAvailable ? "#1db954" : "#f87171";
        ffEl.textContent = h.ffmpegAvailable ? h.ffmpegVersion || "Ready" : "Missing";
        ffEl.style.color = h.ffmpegAvailable ? "#1db954" : "#f87171";
      }
    } catch {
      // ignore
    }
  }

  async function loadMetrics() {
    try {
      const m = await apiFetch("/api/metrics");
      document.getElementById("mCpu").textContent = `${m.cpuPercent.toFixed(1)}%`;
      document.getElementById("mCpuSub").textContent = `${m.cpuCores} core${m.cpuCores > 1 ? "s" : ""}`;
      renderSparkline("sparkCpu", m.cpuHistory, 100, "#f59e0b");

      document.getElementById("mRam").textContent = `${m.ramPercent.toFixed(1)}%`;
      document.getElementById("mRamSub").textContent =
        m.ramTotalBytes > 0 ? `${formatBytes(m.ramUsedBytes)} / ${formatBytes(m.ramTotalBytes)}` : "Linux metric";
      renderSparkline("sparkRam", m.ramHistory, 100, "#f59e0b");

      document.getElementById("mDisk").textContent = `${m.diskPercent.toFixed(1)}%`;
      document.getElementById("mDiskSub").textContent =
        m.diskTotalBytes > 0 ? `${formatBytes(m.diskUsedBytes)} / ${formatBytes(m.diskTotalBytes)}` : "Linux metric";
      document.getElementById("mDiskBar").style.width = `${Math.min(100, m.diskPercent)}%`;

      document.getElementById("mSpeed").textContent = `${formatBytes(m.streamSpeedBps)}/s`;
      document.getElementById("mActiveStreams").textContent = String(m.activeStreams);
      document.getElementById("mStreamedTotal").textContent = formatBytes(m.streamedBytes);
      renderSparkline("sparkSpeed", m.speedHistory, 50, "#f59e0b");

      document.getElementById("infoArch").textContent = `${m.goos}/${m.goarch}`;
      latestServerIp = m.publicIp || "";
      renderServerIp();
      document.getElementById("infoProcRam").textContent = formatBytes(m.processRamBytes);
      document.getElementById("infoGoroutines").textContent = String(m.goroutines);
      document.getElementById("infoServerUp").textContent = formatUptime(m.serverUptimeSec);
      document.getElementById("infoOsUp").textContent = formatUptime(m.osUptimeSec);
    } catch {
      // ignore
    }
  }

  const artistFilterSelect = document.getElementById("artistFilterSelect");
  const statusFilterSelect = document.getElementById("statusFilterSelect");
  const selectAllTracksCb = document.getElementById("selectAllTracksCb");
  const bulkBar = document.getElementById("bulkBar");
  const bulkCountLabel = document.getElementById("bulkCountLabel");
  const bulkSkipPinned = document.getElementById("bulkSkipPinned");
  const bulkClearBtn = document.getElementById("bulkClearBtn");
  const bulkDeleteBtn = document.getElementById("bulkDeleteBtn");

  const selectedTrackIds = new Set();
  let lastFilteredTrackIds = [];
  let bulkConfirmTimer = null;
  let bulkArmed = false;

  function resetBulkConfirm() {
    bulkArmed = false;
    if (bulkConfirmTimer) {
      clearTimeout(bulkConfirmTimer);
      bulkConfirmTimer = null;
    }
    if (bulkDeleteBtn && !bulkDeleteBtn.disabled) {
      bulkDeleteBtn.textContent = "Delete Selected";
    } else if (bulkDeleteBtn) {
      bulkDeleteBtn.textContent = "Delete Selected";
    }
  }

  function syncArtistFilterOptions() {
    if (!artistFilterSelect) return;
    const current = artistFilterSelect.value;
    const artistSet = new Set();
    for (const t of allTracks) {
      const a = (t.artist || "").trim();
      if (a) artistSet.add(a);
    }
    const sorted = Array.from(artistSet).sort((a, b) => a.localeCompare(b));
    artistFilterSelect.innerHTML = `<option value="">All Artists (${sorted.length})</option>`;
    for (const a of sorted) {
      const opt = document.createElement("option");
      opt.value = a;
      opt.textContent = a;
      artistFilterSelect.appendChild(opt);
    }
    if (current && artistSet.has(current)) artistFilterSelect.value = current;
  }

  function getBulkBreakdown() {
    const skip = bulkSkipPinned ? bulkSkipPinned.checked : true;
    let total = 0;
    let pinnedCount = 0;
    let deleteCount = 0;
    let deleteBytes = 0;
    for (const t of allTracks) {
      if (!selectedTrackIds.has(t.id)) continue;
      total++;
      if (t.pinned) pinnedCount++;
      if (skip && t.pinned) continue;
      deleteCount++;
      deleteBytes += t.sizeBytes || 0;
    }
    return { total, pinnedCount, deleteCount, deleteBytes, skip };
  }

  function updateBulkBar() {
    if (!bulkBar || !bulkCountLabel) return;
    resetBulkConfirm();
    const count = selectedTrackIds.size;
    bulkBar.hidden = count === 0;
    if (count > 0) {
      const { pinnedCount, deleteCount, deleteBytes, skip } = getBulkBreakdown();
      if (skip && pinnedCount > 0) {
        bulkCountLabel.textContent = `${deleteCount} will be deleted (${formatBytes(deleteBytes)}) · ${pinnedCount} pinned protected`;
      } else if (!skip && pinnedCount > 0) {
        bulkCountLabel.textContent = `${deleteCount} will be deleted (${formatBytes(deleteBytes)}) · includes ${pinnedCount} pinned`;
      } else {
        bulkCountLabel.textContent = `${deleteCount} selected · ${formatBytes(deleteBytes)}`;
      }
      if (bulkDeleteBtn) {
        bulkDeleteBtn.disabled = deleteCount === 0;
      }
    }
    if (selectAllTracksCb) {
      const visibleSelected = lastFilteredTrackIds.filter((id) => selectedTrackIds.has(id)).length;
      selectAllTracksCb.checked = lastFilteredTrackIds.length > 0 && visibleSelected === lastFilteredTrackIds.length;
      selectAllTracksCb.indeterminate = visibleSelected > 0 && visibleSelected < lastFilteredTrackIds.length;
    }
  }

  if (bulkSkipPinned) bulkSkipPinned.addEventListener("change", updateBulkBar);
  if (artistFilterSelect) artistFilterSelect.addEventListener("change", renderTracks);
  if (statusFilterSelect) statusFilterSelect.addEventListener("change", renderTracks);
  if (selectAllTracksCb) {
    selectAllTracksCb.addEventListener("change", () => {
      if (selectAllTracksCb.checked) {
        for (const id of lastFilteredTrackIds) selectedTrackIds.add(id);
      } else {
        for (const id of lastFilteredTrackIds) selectedTrackIds.delete(id);
      }
      renderTracks();
    });
  }
  if (bulkClearBtn) {
    bulkClearBtn.onclick = () => {
      selectedTrackIds.clear();
      renderTracks();
    };
  }
  if (bulkDeleteBtn) {
    bulkDeleteBtn.onclick = async () => {
      const { deleteCount, pinnedCount, skip } = getBulkBreakdown();
      if (deleteCount === 0) return;
      if (!bulkArmed) {
        bulkArmed = true;
        bulkDeleteBtn.textContent =
          skip && pinnedCount > 0
            ? `Confirm Delete (${deleteCount}, skip ${pinnedCount} pinned)`
            : `Confirm Delete (${deleteCount})`;
        if (bulkConfirmTimer) clearTimeout(bulkConfirmTimer);
        bulkConfirmTimer = setTimeout(() => {
          resetBulkConfirm();
        }, 4000);
        return;
      }
      resetBulkConfirm();
      bulkDeleteBtn.disabled = true;
      bulkDeleteBtn.textContent = "Deleting...";
      try {
        const res = await apiFetch("/api/tracks/bulk-delete", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            ids: Array.from(selectedTrackIds),
            skipPinned: bulkSkipPinned ? bulkSkipPinned.checked : true,
          }),
        });
        selectedTrackIds.clear();
        const skipped = (res.skippedPinned || []).length;
        showToast(
          `Deleted ${res.deletedCount || 0} tracks (${formatBytes(res.freedBytes || 0)} freed)${skipped ? ` · ${skipped} pinned skipped` : ""}`
        );
        await loadTracks();
      } catch (err) {
        showToast(`Bulk delete failed: ${err.message}`);
      } finally {
        bulkDeleteBtn.disabled = false;
        bulkDeleteBtn.textContent = "Delete Selected";
      }
    };
  }

  function renderTracks() {
    const q = searchInput.value.trim().toLowerCase();
    const artistFilter = artistFilterSelect ? artistFilterSelect.value : "";
    const statusFilter = statusFilterSelect ? statusFilterSelect.value : "";
    const sort = sortSelect.value;
    let list = allTracks.filter((t) => {
      if (artistFilter && (t.artist || "").trim() !== artistFilter) return false;
      if (statusFilter === "pinned" && !t.pinned) return false;
      if (statusFilter === "cached" && t.pinned) return false;
      if (q) {
        return (
          (t.title || "").toLowerCase().includes(q) ||
          (t.artist || "").toLowerCase().includes(q) ||
          (t.album || "").toLowerCase().includes(q)
        );
      }
      return true;
    });

    if (sort === "played") list.sort((a, b) => (b.lastPlayedAt || 0) - (a.lastPlayedAt || 0));
    else if (sort === "oldest") list.sort((a, b) => (a.uploadedAt || 0) - (b.uploadedAt || 0));
    else if (sort === "size") list.sort((a, b) => (b.sizeBytes || 0) - (a.sizeBytes || 0));
    else if (sort === "title") list.sort((a, b) => (a.title || "").localeCompare(b.title || ""));
    else if (sort === "artist") list.sort((a, b) => (a.artist || "").localeCompare(b.artist || ""));
    else list.sort((a, b) => (b.uploadedAt || 0) - (a.uploadedAt || 0));

    lastFilteredTrackIds = list.map((t) => t.id);
    libSummary.textContent = `${list.length} of ${allTracks.length} tracks · ${formatBytes(list.reduce((s, t) => s + (t.sizeBytes || 0), 0))}`;

    if (list.length === 0) {
      tracksTbody.innerHTML = `<tr><td colspan="8" class="empty">No matching tracks found.</td></tr>`;
      updateBulkBar();
      return;
    }

    tracksTbody.innerHTML = "";
    for (const t of list) {
      const tr = document.createElement("tr");
      if (t.id === activeTrackId) tr.className = "active-row";

      const tdCheck = document.createElement("td");
      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.checked = selectedTrackIds.has(t.id);
      cb.onchange = () => {
        if (cb.checked) selectedTrackIds.add(t.id);
        else selectedTrackIds.delete(t.id);
        updateBulkBar();
      };
      tdCheck.appendChild(cb);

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

      tr.append(tdCheck, tdTrack, tdAlbum, tdQuality, tdStatus, tdPlayed, tdSize, tdAct);
      tracksTbody.appendChild(tr);
    }
    updateBulkBar();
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

  const playerPlayBtn = document.getElementById("playerPlayBtn");
  const playerPlayIcon = document.getElementById("playerPlayIcon");
  const playerPauseIcon = document.getElementById("playerPauseIcon");
  const playerCurTime = document.getElementById("playerCurTime");
  const playerDurTime = document.getElementById("playerDurTime");
  const playerSeek = document.getElementById("playerSeek");
  const playerMuteBtn = document.getElementById("playerMuteBtn");
  const playerVolIcon = document.getElementById("playerVolIcon");
  const playerMuteIcon = document.getElementById("playerMuteIcon");
  const playerVolume = document.getElementById("playerVolume");

  function fmtTime(sec) {
    if (!Number.isFinite(sec) || sec < 0) return "0:00";
    const s = Math.floor(sec);
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
  }

  function syncPlayerPlayState() {
    const playing = !audioEl.paused && !audioEl.ended && Boolean(audioEl.getAttribute("src"));
    if (playerPlayIcon) playerPlayIcon.hidden = playing;
    if (playerPauseIcon) playerPauseIcon.hidden = !playing;
  }

  function syncPlayerProgress() {
    const dur = Number.isFinite(audioEl.duration) ? audioEl.duration : 0;
    const cur = Number.isFinite(audioEl.currentTime) ? audioEl.currentTime : 0;
    if (playerCurTime) playerCurTime.textContent = fmtTime(cur);
    if (playerDurTime) playerDurTime.textContent = fmtTime(dur);
    if (playerSeek) {
      playerSeek.max = dur > 0 ? String(dur) : "100";
      playerSeek.value = dur > 0 ? String(cur) : "0";
      const pct = dur > 0 ? Math.min(100, (cur / dur) * 100) : 0;
      playerSeek.style.setProperty("--pct", `${pct.toFixed(1)}%`);
    }
  }

  function syncPlayerVolume() {
    const muted = audioEl.muted || audioEl.volume === 0;
    if (playerVolIcon) playerVolIcon.hidden = muted;
    if (playerMuteIcon) playerMuteIcon.hidden = !muted;
    if (playerVolume) {
      const v = audioEl.muted ? 0 : audioEl.volume;
      playerVolume.value = String(v);
      playerVolume.style.setProperty("--pct", `${(v * 100).toFixed(0)}%`);
    }
  }

  if (playerPlayBtn) {
    playerPlayBtn.onclick = () => {
      if (!audioEl.getAttribute("src")) return;
      if (audioEl.paused) audioEl.play().catch(() => {});
      else audioEl.pause();
    };
  }
  if (playerSeek) {
    playerSeek.oninput = () => {
      if (!audioEl.getAttribute("src")) return;
      const val = Number(playerSeek.value);
      if (Number.isFinite(val)) {
        audioEl.currentTime = val;
        syncPlayerProgress();
      }
    };
  }
  if (playerVolume) {
    audioEl.volume = Number(playerVolume.value) || 0.9;
    playerVolume.oninput = () => {
      const v = Number(playerVolume.value);
      audioEl.muted = v <= 0;
      audioEl.volume = Math.max(0, Math.min(1, v));
      syncPlayerVolume();
    };
  }
  if (playerMuteBtn) {
    playerMuteBtn.onclick = () => {
      audioEl.muted = !audioEl.muted;
      syncPlayerVolume();
    };
  }
  audioEl.addEventListener("play", syncPlayerPlayState);
  audioEl.addEventListener("pause", syncPlayerPlayState);
  audioEl.addEventListener("timeupdate", syncPlayerProgress);
  audioEl.addEventListener("loadedmetadata", syncPlayerProgress);
  audioEl.addEventListener("volumechange", syncPlayerVolume);
  syncPlayerVolume();
  syncPlayerProgress();

  audioEl.addEventListener("ended", () => {
    syncPlayerPlayState();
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
      const validIds = new Set(allTracks.map((t) => t.id));
      for (const id of Array.from(selectedTrackIds)) {
        if (!validIds.has(id)) selectedTrackIds.delete(id);
      }
      for (const id of Array.from(selectedNewPlTrackIds)) {
        if (!validIds.has(id)) selectedNewPlTrackIds.delete(id);
      }
      syncArtistFilterOptions();
      renderTracks();
      renderNewPlTrackPicker();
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

  async function checkUpdates(force = false, notify = force) {
    try {
      const st = await apiFetch(`/api/update/check${force ? "?force=1" : ""}`);
      if (!st.configured) {
        updateBanner.hidden = true;
        updateStatusText.textContent = `v${st.currentVersion} · Set MAZZI_GITHUB_REPO to enable auto-updates`;
        if (notify) showToast("Set MAZZI_GITHUB_REPO in .env to enable updates");
        return;
      }
      if (st.error) {
        updateStatusText.textContent = `Update check error: ${st.error}`;
        if (notify) showToast(st.error);
        return;
      }
      if (st.updateAvailable) {
        updateText.textContent = `New version v${st.latestVersion} available (current v${st.currentVersion})`;
        updateNotesLink.href = st.releaseUrl || "#";
        updateBanner.hidden = false;
        updateStatusText.textContent = `Update available: v${st.latestVersion}`;
        if (notify) showToast(`Update available: v${st.latestVersion}`);
      } else {
        updateBanner.hidden = true;
        updateStatusText.textContent = `Up to date (v${st.currentVersion})`;
        if (notify) showToast(`Up to date (v${st.currentVersion})`);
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

  let expandedClientId = null;

  async function loadClients() {
    try {
      const data = await apiFetch("/api/clients");
      allClients = data.clients || [];
      renderClients();
    } catch {
      // ignore
    }
  }

  function makeInviteCode(c) {
    const payload = JSON.stringify({ u: window.location.origin, t: c.token, n: c.name });
    const encoded = btoa(unescape(encodeURIComponent(payload)))
      .replace(/\+/g, "-")
      .replace(/\//g, "_")
      .replace(/=+$/, "");
    return `mazzi:${encoded}`;
  }

  function openEditClientModal(c) {
    document.getElementById("editClientId").value = c.id;
    document.getElementById("editClientTitle").textContent = `Edit ${c.name}`;
    document.getElementById("editClientName").value = c.name || "";
    document.getElementById("editClientRole").value = c.role || "friend";
    document.getElementById("editClientMaxDev").value = String(c.maxDevices ?? 3);
    document.getElementById("editClientLimitGB").value = c.monthlyLimitBytes ? String((c.monthlyLimitBytes / (1024 ** 3)).toFixed(1)) : "0";
    document.getElementById("editClientExpiry").value = c.expiresAt ? new Date(c.expiresAt).toISOString().slice(0, 10) : "";
    document.getElementById("editClientNote").value = c.note || "";
    document.getElementById("editClientAllowUpload").checked = c.allowUpload !== false;
    document.getElementById("clientEditModal").hidden = false;
  }

  function closeEditClientModal() {
    document.getElementById("clientEditModal").hidden = true;
  }

  async function renderClientDetailRow(clientId, container) {
    container.innerHTML = `<div class="muted">Loading devices &amp; 14-day stats...</div>`;
    try {
      const data = await apiFetch(`/api/clients/${encodeURIComponent(clientId)}/details`);
      const devices = data.devices || [];
      const stats = data.dailyStats || [];
      const c = data.client || {};

      const grid = document.createElement("div");
      grid.className = "detail-grid";

      // Left: Devices list
      const devBox = document.createElement("div");
      const devHead = document.createElement("div");
      devHead.style.cssText = "font-size:12px;font-weight:700;margin-bottom:8px;color:var(--text)";
      devHead.textContent = `Registered Devices (${devices.length}${c.maxDevices > 0 ? " / " + c.maxDevices : ""})`;
      devBox.appendChild(devHead);

      if (!devices.length) {
        const empty = document.createElement("div");
        empty.className = "muted";
        empty.textContent = "No devices have connected with this token yet.";
        devBox.appendChild(empty);
      } else {
        for (const d of devices) {
          const card = document.createElement("div");
          card.className = `device-card${d.blocked ? " blocked" : ""}`;
          const info = document.createElement("div");
          const title = document.createElement("div");
          title.style.cssText = "font-weight:600;font-size:12px";
          const rawName = (d.deviceName || "").trim();
          const osLabel = d.deviceOs || "Unknown";
          const friendlyName =
            !rawName || rawName.startsWith("Device dev_") || rawName.startsWith("dev_")
              ? osLabel !== "Unknown"
                ? `${osLabel} Desktop`
                : "Desktop App"
              : rawName;
          title.textContent = `${friendlyName}${d.blocked ? " (Blocked)" : ""}`;
          const sub = document.createElement("div");
          sub.className = "track-artist-cell mono";
          sub.textContent = `${d.deviceOs || "Unknown"} · ${d.appVersion ? "v" + d.appVersion + " · " : ""}${d.lastIp ? (ipRevealed ? d.lastIp : "•••.•••.•••.•••") : "—"} · ${formatBytes(d.bytesUsed || 0)} · ${formatRelative(d.lastSeenAt)}`;
          info.append(title, sub);

          const btns = document.createElement("div");
          btns.className = "actions-cell";
          const blkBtn = document.createElement("button");
          blkBtn.className = d.blocked ? "btn btn-primary" : "btn btn-ghost";
          blkBtn.textContent = d.blocked ? "Unblock" : "Block";
          blkBtn.onclick = async () => {
            try {
              await apiFetch(`/api/clients/${encodeURIComponent(clientId)}/devices/${encodeURIComponent(d.deviceId)}/block`, {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ blocked: !d.blocked }),
              });
              showToast(`Device ${d.blocked ? "unblocked" : "blocked"}`);
              await loadClients();
            } catch (e) { showToast(e.message); }
          };
          const rmBtn = document.createElement("button");
          rmBtn.className = "btn btn-danger";
          rmBtn.textContent = "Remove";
          rmBtn.onclick = async () => {
            if (!confirm(`Remove device "${d.deviceName}"?`)) return;
            try {
              await apiFetch(`/api/clients/${encodeURIComponent(clientId)}/devices/${encodeURIComponent(d.deviceId)}`, { method: "DELETE" });
              showToast("Device removed");
              await loadClients();
            } catch (e) { showToast(e.message); }
          };
          btns.append(blkBtn, rmBtn);
          card.append(info, btns);
          devBox.appendChild(card);
        }
      }

      // Right: 14-day sparkline & summary
      const statBox = document.createElement("div");
      const statHead = document.createElement("div");
      statHead.style.cssText = "font-size:12px;font-weight:700;margin-bottom:8px;color:var(--text)";
      statHead.textContent = "14-Day Activity (Blue: Stream · Green: Upload)";
      statBox.appendChild(statHead);

      const spark = document.createElement("div");
      spark.className = "sparkline";
      const maxVal = Math.max(1, ...stats.map((s) => Math.max(s.bytesDown || 0, s.bytesUp || 0)));
      if (!stats.length) {
        spark.innerHTML = `<div class="muted" style="margin:auto">No daily traffic yet.</div>`;
      } else {
        for (const s of stats) {
          const col = document.createElement("div");
          col.className = "spark-col";
          col.title = `${s.day}: ↓ ${formatBytes(s.bytesDown || 0)} · ↑ ${formatBytes(s.bytesUp || 0)} · ${s.plays || 0} plays`;
          const bar = document.createElement("div");
          bar.className = "spark-bar";
          bar.style.height = `${Math.max(4, Math.round(((s.bytesDown || 0) / maxVal) * 52))}px`;
          col.appendChild(bar);
          if ((s.bytesUp || 0) > 0) {
            const up = document.createElement("div");
            up.className = "spark-bar up";
            up.style.height = `${Math.max(3, Math.round(((s.bytesUp || 0) / maxVal) * 28))}px`;
            col.appendChild(up);
          }
          spark.appendChild(col);
        }
      }
      statBox.appendChild(spark);

      const meta = document.createElement("div");
      meta.className = "track-artist-cell mono";
      meta.style.marginTop = "8px";
      meta.textContent = `Distinct IPs (24h): ${c.distinctIps24h || 0} · Total Plays: ${c.playsTotal || 0} · Helped Friends: ${c.helpedPlays || 0}×`;
      statBox.appendChild(meta);

      grid.append(devBox, statBox);
      container.innerHTML = "";
      container.appendChild(grid);
    } catch (e) {
      container.innerHTML = `<div class="muted">Failed to load details: ${e.message}</div>`;
    }
  }

  function renderOverviewCommunity() {
    const liveList = document.getElementById("ovLiveList");
    const liveBadge = document.getElementById("ovLiveBadge");
    const contribList = document.getElementById("ovContribList");
    if (!liveList || !contribList || !liveBadge) return;

    const liveItems = [];
    for (const c of allClients) {
      for (const s of c.liveNow || []) {
        liveItems.push({ member: c.name, role: c.role || "friend", session: s });
      }
    }
    liveBadge.innerHTML = `<span class="live-dot"></span>${liveItems.length} live`;

    if (!liveItems.length) {
      liveList.innerHTML = `<div class="empty">Nobody is streaming right now.</div>`;
    } else {
      liveList.innerHTML = "";
      for (const item of liveItems.slice(0, 6)) {
        const el = document.createElement("div");
        el.className = "job-item";
        const left = document.createElement("div");
        const title = document.createElement("div");
        title.style.fontWeight = "600";
        title.textContent = `${item.member} · ${item.session.title || "Track"}`;
        const sub = document.createElement("div");
        sub.className = "track-artist-cell";
        const osLabel = item.session.deviceOs || "Unknown";
        const rawDev = (item.session.deviceName || "").trim();
        const devLabel =
          !rawDev || rawDev.startsWith("Device dev_") || rawDev.startsWith("dev_")
            ? osLabel !== "Unknown"
              ? `${osLabel} Desktop`
              : "Desktop App"
            : `${rawDev} (${osLabel})`;
        sub.textContent = `${item.session.artist || "Unknown"} · ${devLabel}`;
        left.append(title, sub);
        const right = document.createElement("span");
        right.className = "pill live";
        right.innerHTML = `<span class="live-dot"></span>Live`;
        el.append(left, right);
        liveList.appendChild(el);
      }
    }

    const top = [...allClients]
      .filter((c) => (c.tracksUploaded || 0) > 0 || (c.helpedPlays || 0) > 0)
      .sort((a, b) => (b.tracksUploaded || 0) - (a.tracksUploaded || 0) || (b.helpedPlays || 0) - (a.helpedPlays || 0))
      .slice(0, 5);

    if (!top.length) {
      contribList.innerHTML = `<div class="empty">No community contributions yet.</div>`;
    } else {
      contribList.innerHTML = "";
      top.forEach((c, idx) => {
        const el = document.createElement("div");
        el.className = "job-item";
        const left = document.createElement("div");
        const title = document.createElement("div");
        title.style.fontWeight = "600";
        const medal = idx === 0 ? "🥇" : idx === 1 ? "🥈" : idx === 2 ? "🥉" : `#${idx + 1}`;
        title.textContent = `${medal} ${c.name}`;
        const sub = document.createElement("div");
        sub.className = "track-artist-cell";
        sub.textContent = `↑ ${c.tracksUploaded || 0} songs · ${formatBytes(c.bytesUploaded || 0)} · Helped ${c.helpedPlays || 0}×`;
        left.append(title, sub);
        const right = document.createElement("span");
        right.className = `pill ${c.balanceBadge || "contributor"}`;
        right.textContent = c.balanceBadge || "new";
        el.append(left, right);
        contribList.appendChild(el);
      });
    }
  }

  function renderClients() {
    renderOverviewCommunity();
    const liveCount = allClients.reduce((s, c) => s + ((c.liveNow && c.liveNow.length) ? c.liveNow.length : 0), 0);
    const totalDevices = allClients.reduce((s, c) => s + (c.activeDevices || 0), 0);
    const monthBytes = allClients.reduce((s, c) => s + (c.monthlyBytesUsed || 0), 0);
    const topContrib = [...allClients]
      .filter((c) => (c.tracksUploaded || 0) > 0)
      .sort((a, b) => (b.tracksUploaded || 0) - (a.tracksUploaded || 0))[0];

    document.getElementById("clLive").textContent = String(liveCount);
    document.getElementById("clDevices").textContent = String(totalDevices);
    document.getElementById("clMonthTraffic").textContent = formatBytes(monthBytes);
    document.getElementById("clTopContrib").textContent = topContrib ? `${topContrib.name} (${topContrib.tracksUploaded})` : "—";

    const alertsBanner = document.getElementById("clAlertsBanner");
    const alerts = [];
    let hasHigh = false;
    for (const c of allClients) {
      if (c.riskReasons && c.riskReasons.length) {
        if (c.riskLevel === "high") hasHigh = true;
        alerts.push(`${c.riskLevel === "high" ? "🚨" : "⚠️"} ${c.name}: ${c.riskReasons.join(" · ")}`);
      }
    }
    if (alerts.length) {
      alertsBanner.hidden = false;
      alertsBanner.className = `alerts-banner${hasHigh ? " high" : ""}`;
      alertsBanner.innerHTML = "";
      for (const a of alerts) {
        const div = document.createElement("div");
        div.textContent = a;
        alertsBanner.appendChild(div);
      }
    } else {
      alertsBanner.hidden = true;
    }

    if (!allClients.length) {
      clientsTbody.innerHTML = `<tr><td colspan="7" class="empty">No members yet. Add a friend or family member above to issue their token.</td></tr>`;
      return;
    }
    clientsTbody.innerHTML = "";
    for (const c of allClients) {
      const tr = document.createElement("tr");

      // Enabled toggle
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

      // Member name + role + live + risk badges
      const tdName = document.createElement("td");
      const nameRow = document.createElement("div");
      nameRow.className = "member-name-row";
      const nameSpan = document.createElement("span");
      nameSpan.className = "track-title-cell";
      nameSpan.textContent = c.name;
      const rolePill = document.createElement("span");
      rolePill.className = `pill ${c.role || "friend"}`;
      rolePill.textContent = c.role || "friend";
      nameRow.append(nameSpan, rolePill);

      if (c.liveNow && c.liveNow.length) {
        const lp = document.createElement("span");
        lp.className = "pill live";
        lp.title = `${c.liveNow[0].deviceName}: ${c.liveNow[0].artist} - ${c.liveNow[0].title}`;
        lp.innerHTML = `<span class="live-dot"></span>Live`;
        nameRow.appendChild(lp);
      }
      if (c.riskLevel === "high" || c.riskLevel === "warn") {
        const rp = document.createElement("span");
        rp.className = `pill risk-${c.riskLevel}`;
        rp.title = (c.riskReasons || []).join("\n");
        rp.textContent = c.riskLevel === "high" ? "Shared?" : "Alert";
        nameRow.appendChild(rp);
      }
      const subRow = document.createElement("div");
      subRow.className = "track-artist-cell mono";
      subRow.textContent = c.liveNow && c.liveNow.length
        ? `Playing: ${c.liveNow[0].title} (${c.liveNow[0].deviceName})`
        : `${c.token ? c.token.slice(0, 8) + "…" + c.token.slice(-4) : ""}${c.note ? " · " + c.note : ""}`;
      tdName.append(nameRow, subRow);

      // Devices count
      const tdDev = document.createElement("td");
      const devBtn = document.createElement("button");
      devBtn.type = "button";
      devBtn.className = "btn btn-ghost";
      devBtn.style.padding = "4px 10px";
      devBtn.textContent = `${c.activeDevices || 0} / ${c.maxDevices > 0 ? c.maxDevices : "∞"}`;
      devBtn.title = "View registered devices & 14-day stats";
      devBtn.onclick = () => {
        expandedClientId = expandedClientId === c.id ? null : c.id;
        renderClients();
      };
      tdDev.appendChild(devBtn);

      // Contribution
      const tdContrib = document.createElement("td");
      const conMain = document.createElement("div");
      conMain.className = "mono";
      conMain.style.fontSize = "12px";
      conMain.textContent = `↑ ${c.tracksUploaded || 0} songs · ${formatBytes(c.bytesUploaded || 0)}`;
      const conSub = document.createElement("div");
      conSub.className = "track-artist-cell";
      conSub.textContent = `Helped ${c.helpedPlays || 0}× · ${c.balanceBadge || "new"}`;
      tdContrib.append(conMain, conSub);

      // Consumption
      const tdCons = document.createElement("td");
      const consMain = document.createElement("div");
      consMain.className = "mono";
      consMain.style.fontSize = "12px";
      consMain.textContent = `↓ ${formatBytes(c.monthlyBytesUsed || 0)}${c.monthlyLimitBytes > 0 ? " / " + formatBytes(c.monthlyLimitBytes) : ""}`;
      const consSub = document.createElement("div");
      consSub.className = "track-artist-cell mono";
      consSub.textContent = `Total: ${formatBytes(c.bytesUsed || 0)}`;
      tdCons.append(consMain);
      if (c.monthlyLimitBytes > 0) {
        const pct = Math.min(100, Math.round(((c.monthlyBytesUsed || 0) / c.monthlyLimitBytes) * 100));
        const bar = document.createElement("div");
        bar.className = "quota-bar";
        const fill = document.createElement("div");
        fill.className = `quota-fill${pct >= 95 ? " high" : pct >= 75 ? " warn" : ""}`;
        fill.style.width = `${pct}%`;
        bar.appendChild(fill);
        tdCons.appendChild(bar);
      }
      tdCons.appendChild(consSub);

      // Last seen
      const tdUsed = document.createElement("td");
      tdUsed.textContent = formatRelative(c.lastUsedAt);

      // Actions
      const tdAct = document.createElement("td");
      tdAct.className = "right";
      const wrap = document.createElement("div");
      wrap.className = "actions-cell";

      const inviteBtn = document.createElement("button");
      inviteBtn.className = "btn btn-primary";
      inviteBtn.textContent = "Invite";
      inviteBtn.title = "Copy mazzi:... invite code";
      inviteBtn.onclick = async () => {
        const code = makeInviteCode(c);
        try {
          await navigator.clipboard.writeText(code);
          showToast(`Invite code copied for ${c.name}`);
        } catch {
          showToast(code);
        }
      };

      const editBtn = document.createElement("button");
      editBtn.className = "btn btn-ghost";
      editBtn.textContent = "Edit";
      editBtn.onclick = () => openEditClientModal(c);

      const rotateBtn = document.createElement("button");
      rotateBtn.className = "btn btn-ghost";
      rotateBtn.textContent = "Rotate";
      rotateBtn.title = "Issue new token while keeping playlists & history";
      rotateBtn.onclick = async () => {
        if (!confirm(`Rotate token for "${c.name}"? Old token will stop working immediately (playlists & history stay safe).`)) return;
        try {
          await apiFetch(`/api/clients/${encodeURIComponent(c.id)}/rotate`, { method: "POST" });
          showToast(`Token rotated for ${c.name}`);
          await loadClients();
        } catch (e) { showToast(e.message); }
      };

      const delBtn = document.createElement("button");
      delBtn.className = "btn btn-danger";
      delBtn.textContent = "Delete";
      delBtn.onclick = async () => {
        if (!confirm(`Delete member "${c.name}" and all their devices?`)) return;
        try {
          await apiFetch(`/api/clients/${encodeURIComponent(c.id)}`, { method: "DELETE" });
          if (expandedClientId === c.id) expandedClientId = null;
          showToast(`Deleted "${c.name}"`);
          await loadClients();
        } catch (e) { showToast(e.message); }
      };

      wrap.append(inviteBtn, editBtn, rotateBtn, delBtn);
      tdAct.append(wrap);
      tr.append(tdEn, tdName, tdDev, tdContrib, tdCons, tdUsed, tdAct);
      clientsTbody.appendChild(tr);

      if (expandedClientId === c.id) {
        const dtr = document.createElement("tr");
        dtr.className = "detail-row";
        const dtd = document.createElement("td");
        dtd.colSpan = 7;
        dtr.appendChild(dtd);
        clientsTbody.appendChild(dtr);
        void renderClientDetailRow(c.id, dtd);
      }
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
      if (s && serverDownloadsToggle) {
        serverDownloadsToggle.checked = Boolean(s.serverDownloadsEnabled);
      }
    } catch {
      // ignore
    }
  }

  if (serverDownloadsToggle) {
    serverDownloadsToggle.onchange = async () => {
      const next = serverDownloadsToggle.checked;
      serverDownloadsToggle.disabled = true;
      try {
        await apiFetch("/api/settings", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ serverDownloadsEnabled: next }),
        });
        showToast(
          next
            ? "Server-side yt-dlp/FFmpeg enabled"
            : "Server-side yt-dlp/FFmpeg disabled (recommended for VPS)"
        );
        await loadHealth();
      } catch (err) {
        serverDownloadsToggle.checked = !next;
        showToast(`Save failed: ${err.message}`);
      } finally {
        serverDownloadsToggle.disabled = false;
      }
    };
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

  function escapeHtml(str) {
    return String(str ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  async function loadMoroccoArtists() {
    const statusEl = document.getElementById("moroccoReleasesStatus");
    const countEl = document.getElementById("moroccoSeedCount");
    const listEl = document.getElementById("moroccoSeedList");
    if (!listEl) return;
    try {
      const data = await apiFetch("/api/admin/morocco/artists");
      const artists = Array.isArray(data.artists) ? data.artists : [];
      if (countEl) countEl.textContent = String(artists.length);
      if (statusEl) {
        const updated = data.updatedAt ? new Date(data.updatedAt).toLocaleString() : "never";
        statusEl.textContent = `Cached every 6h · ${data.releaseCount || 0} releases from ${data.artistsUsed || 0} artists · Updated: ${updated}`;
      }
      if (artists.length === 0) {
        listEl.innerHTML = `<span class="muted" style="font-size:12px">No custom artists yet — search above to add Moroccan artists (auto-merged with Top Morocco charts &amp; playlists).</span>`;
        return;
      }
      listEl.innerHTML = artists
        .map((a) => {
          const pic = a.picture
            ? `<img src="${escapeHtml(a.picture)}" alt="" style="width:22px;height:22px;border-radius:50%;object-fit:cover" />`
            : "";
          return `<span style="display:inline-flex;align-items:center;gap:6px;padding:4px 8px 4px 5px;border-radius:999px;background:rgba(255,255,255,0.06);border:1px solid rgba(255,255,255,0.08);font-size:12px">
            ${pic}
            <span>${escapeHtml(a.name)}</span>
            <button type="button" data-remove-morocco-id="${escapeHtml(a.id)}" title="Remove ${escapeHtml(a.name)}" style="background:none;border:none;color:var(--muted);cursor:pointer;font-size:14px;line-height:1;padding:0 2px">&times;</button>
          </span>`;
        })
        .join("");
      listEl.querySelectorAll("[data-remove-morocco-id]").forEach((btn) => {
        btn.onclick = async () => {
          const id = btn.getAttribute("data-remove-morocco-id");
          if (!id) return;
          btn.disabled = true;
          try {
            await apiFetch(`/api/admin/morocco/artists/${encodeURIComponent(id)}`, { method: "DELETE" });
            showToast("Artist removed — releases refreshing");
            await loadMoroccoArtists();
          } catch (err) {
            showToast(`Remove failed: ${err.message}`);
            btn.disabled = false;
          }
        };
      });
    } catch {
      // ignore
    }
  }

  const moroccoSearchInput = document.getElementById("moroccoArtistSearchInput");
  const moroccoSearchBtn = document.getElementById("moroccoArtistSearchBtn");
  const moroccoResultsEl = document.getElementById("moroccoArtistResults");
  const refreshMoroccoBtn = document.getElementById("refreshMoroccoReleasesBtn");

  async function runMoroccoArtistSearch() {
    if (!moroccoSearchInput || !moroccoResultsEl) return;
    const q = moroccoSearchInput.value.trim();
    if (!q) {
      moroccoResultsEl.innerHTML = "";
      return;
    }
    if (moroccoSearchBtn) moroccoSearchBtn.disabled = true;
    moroccoResultsEl.innerHTML = `<span class="muted" style="font-size:12px">Searching Deezer...</span>`;
    try {
      const data = await apiFetch(`/api/admin/deezer/artists?q=${encodeURIComponent(q)}`);
      const items = Array.isArray(data.artists) ? data.artists : [];
      if (items.length === 0) {
        moroccoResultsEl.innerHTML = `<span class="muted" style="font-size:12px">No matching Deezer artists found.</span>`;
        return;
      }
      moroccoResultsEl.innerHTML = items
        .map((a) => {
          const pic = a.picture
            ? `<img src="${escapeHtml(a.picture)}" alt="" style="width:28px;height:28px;border-radius:50%;object-fit:cover" />`
            : "";
          const fans = a.nbFan ? `${Math.round(a.nbFan / 1000)}K fans` : "";
          return `<div style="display:inline-flex;align-items:center;gap:8px;padding:5px 8px;border-radius:10px;background:rgba(245,158,11,0.08);border:1px solid rgba(245,158,11,0.22);font-size:12px">
            ${pic}
            <div style="display:flex;flex-direction:column;line-height:1.15">
              <strong>${escapeHtml(a.name)}</strong>
              <span class="muted" style="font-size:10px">${escapeHtml(a.id)}${fans ? " · " + fans : ""}</span>
            </div>
            <button type="button" class="btn btn-accent" style="padding:3px 9px;font-size:11px" data-add-id="${escapeHtml(a.id)}" data-add-name="${escapeHtml(a.name)}" data-add-pic="${escapeHtml(a.picture || "")}">+ Add</button>
          </div>`;
        })
        .join("");
      moroccoResultsEl.querySelectorAll("[data-add-id]").forEach((btn) => {
        btn.onclick = async () => {
          const id = btn.getAttribute("data-add-id");
          const name = btn.getAttribute("data-add-name");
          const picture = btn.getAttribute("data-add-pic") || "";
          btn.disabled = true;
          try {
            const res = await apiFetch("/api/admin/morocco/artists", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ id, name, picture }),
            });
            showToast(res.duplicate ? `${name} is already in the list` : `Added ${name} — releases refreshing`);
            await loadMoroccoArtists();
          } catch (err) {
            showToast(`Add failed: ${err.message}`);
            btn.disabled = false;
          }
        };
      });
    } catch (err) {
      moroccoResultsEl.innerHTML = `<span class="muted" style="font-size:12px">Search failed: ${escapeHtml(err.message)}</span>`;
    } finally {
      if (moroccoSearchBtn) moroccoSearchBtn.disabled = false;
    }
  }

  if (moroccoSearchBtn) {
    moroccoSearchBtn.onclick = () => runMoroccoArtistSearch();
  }
  if (moroccoSearchInput) {
    moroccoSearchInput.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        runMoroccoArtistSearch();
      }
    });
  }
  if (refreshMoroccoBtn) {
    refreshMoroccoBtn.onclick = async () => {
      refreshMoroccoBtn.disabled = true;
      try {
        const res = await apiFetch("/api/admin/morocco/releases/refresh", { method: "POST" });
        showToast(`Refreshed ${res.releases ? res.releases.length : 0} Morocco releases`);
        await loadMoroccoArtists();
      } catch (err) {
        showToast(`Refresh failed: ${err.message}`);
      } finally {
        refreshMoroccoBtn.disabled = false;
      }
    };
  }

  // ===== Admin Playlists Manager & Official Mazzi Playlist Creator =====
  let allAdminPlaylists = [];
  const selectedNewPlTrackIds = new Set();
  const playlistsTbody = document.getElementById("playlistsTbody");
  const playlistsSummary = document.getElementById("playlistsSummary");
  const plSearchInput = document.getElementById("plSearchInput");
  const refreshPlaylistsBtn = document.getElementById("refreshPlaylistsBtn");
  const newPlName = document.getElementById("newPlName");
  const newPlDesc = document.getElementById("newPlDesc");
  const newPlCover = document.getElementById("newPlCover");
  const newPlPublic = document.getElementById("newPlPublic");
  const newPlTrackSearch = document.getElementById("newPlTrackSearch");
  const newPlTrackPicker = document.getElementById("newPlTrackPicker");
  const newPlTrackCount = document.getElementById("newPlTrackCount");
  const createPlBtn = document.getElementById("createPlBtn");

  function renderNewPlTrackPicker() {
    if (!newPlTrackPicker) return;
    const q = newPlTrackSearch ? newPlTrackSearch.value.trim().toLowerCase() : "";
    const filtered = q
      ? allTracks.filter(
          (t) =>
            (t.title || "").toLowerCase().includes(q) ||
            (t.artist || "").toLowerCase().includes(q)
        )
      : allTracks;
    if (newPlTrackCount) newPlTrackCount.textContent = String(selectedNewPlTrackIds.size);
    if (filtered.length === 0) {
      newPlTrackPicker.innerHTML = `<span class="muted" style="font-size:12px;padding:6px">No matching server tracks.</span>`;
      return;
    }
    newPlTrackPicker.innerHTML = "";
    for (const t of filtered.slice(0, 120)) {
      const label = document.createElement("label");
      label.style.cssText = "display:flex;align-items:center;gap:8px;padding:5px 8px;border-radius:8px;background:rgba(255,255,255,0.04);font-size:12px;cursor:pointer;overflow:hidden";
      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.checked = selectedNewPlTrackIds.has(t.id);
      cb.onchange = () => {
        if (cb.checked) selectedNewPlTrackIds.add(t.id);
        else selectedNewPlTrackIds.delete(t.id);
        if (newPlTrackCount) newPlTrackCount.textContent = String(selectedNewPlTrackIds.size);
      };
      const span = document.createElement("span");
      span.style.cssText = "white-space:nowrap;overflow:hidden;text-overflow:ellipsis";
      span.textContent = `${t.title || t.fileName} — ${t.artist || "Unknown"}`;
      label.append(cb, span);
      newPlTrackPicker.appendChild(label);
    }
  }

  function renderPlaylists() {
    if (!playlistsTbody) return;
    const q = plSearchInput ? plSearchInput.value.trim().toLowerCase() : "";
    const list = q
      ? allAdminPlaylists.filter(
          (p) =>
            (p.name || "").toLowerCase().includes(q) ||
            (p.ownerName || "").toLowerCase().includes(q)
        )
      : allAdminPlaylists;
    if (playlistsSummary) {
      playlistsSummary.textContent = `${list.length} of ${allAdminPlaylists.length} playlists`;
    }
    if (list.length === 0) {
      playlistsTbody.innerHTML = `<tr><td colspan="6" class="empty">No playlists found.</td></tr>`;
      return;
    }
    playlistsTbody.innerHTML = "";
    for (const p of list) {
      const tr = document.createElement("tr");
      const tdName = document.createElement("td");
      tdName.innerHTML = `<div class="track-title-cell">${escapeHtml(p.name)} ${
        p.isOfficial ? `<span class="badge-blue" style="margin-left:6px;font-size:10px">Mazzi</span>` : ""
      }</div><div class="track-artist-cell">${escapeHtml(p.description || "")}</div>`;

      const tdOwner = document.createElement("td");
      tdOwner.textContent = p.ownerName || p.ownerId;

      const tdCount = document.createElement("td");
      tdCount.className = "mono";
      tdCount.textContent = `${p.trackCount || 0} songs`;

      const tdLikes = document.createElement("td");
      tdLikes.className = "mono";
      tdLikes.textContent = String(p.likesCount || 0);

      const tdVis = document.createElement("td");
      const visBtn = document.createElement("button");
      visBtn.type = "button";
      visBtn.className = p.isPublic ? "badge-green" : "badge-muted";
      visBtn.style.cssText = "border:none;cursor:pointer";
      visBtn.textContent = p.isPublic ? "Public" : "Private";
      visBtn.title = "Click to toggle Public / Private";
      visBtn.onclick = async () => {
        visBtn.disabled = true;
        try {
          await apiFetch(`/api/admin/playlists/${encodeURIComponent(p.ownerId)}/${encodeURIComponent(p.id)}`, {
            method: "PATCH",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ isPublic: !p.isPublic }),
          });
          showToast(`"${p.name}" set to ${!p.isPublic ? "Public" : "Private"}`);
          await loadPlaylists();
        } catch (err) {
          showToast(`Update failed: ${err.message}`);
          visBtn.disabled = false;
        }
      };
      tdVis.appendChild(visBtn);

      const tdAct = document.createElement("td");
      tdAct.className = "right";
      const delBtn = document.createElement("button");
      delBtn.type = "button";
      delBtn.className = "btn btn-danger";
      delBtn.textContent = "Delete";
      let delArmed = false;
      delBtn.onclick = async () => {
        if (!delArmed) {
          delArmed = true;
          delBtn.textContent = "Confirm?";
          setTimeout(() => {
            delArmed = false;
            delBtn.textContent = "Delete";
          }, 3500);
          return;
        }
        delBtn.disabled = true;
        try {
          await apiFetch(`/api/admin/playlists/${encodeURIComponent(p.ownerId)}/${encodeURIComponent(p.id)}`, {
            method: "DELETE",
          });
          showToast(`Deleted playlist "${p.name}"`);
          await loadPlaylists();
        } catch (err) {
          showToast(`Delete failed: ${err.message}`);
          delBtn.disabled = false;
        }
      };
      tdAct.appendChild(delBtn);

      tr.append(tdName, tdOwner, tdCount, tdLikes, tdVis, tdAct);
      playlistsTbody.appendChild(tr);
    }
  }

  async function loadPlaylists() {
    if (!playlistsTbody) return;
    try {
      const data = await apiFetch("/api/admin/playlists");
      allAdminPlaylists = Array.isArray(data.playlists) ? data.playlists : [];
      renderPlaylists();
    } catch {
      // ignore
    }
  }

  if (plSearchInput) plSearchInput.addEventListener("input", renderPlaylists);
  if (refreshPlaylistsBtn) refreshPlaylistsBtn.onclick = () => loadPlaylists();
  if (newPlTrackSearch) newPlTrackSearch.addEventListener("input", renderNewPlTrackPicker);
  if (createPlBtn) {
    createPlBtn.onclick = async () => {
      const name = newPlName ? newPlName.value.trim() : "";
      if (!name) {
        showToast("Playlist name is required");
        if (newPlName) newPlName.focus();
        return;
      }
      createPlBtn.disabled = true;
      try {
        await apiFetch("/api/admin/playlists", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            name,
            description: newPlDesc ? newPlDesc.value.trim() : "",
            coverUrl: newPlCover ? newPlCover.value.trim() : "",
            isPublic: newPlPublic ? newPlPublic.checked : true,
            trackIds: Array.from(selectedNewPlTrackIds),
          }),
        });
        if (newPlName) newPlName.value = "";
        if (newPlDesc) newPlDesc.value = "";
        if (newPlCover) newPlCover.value = "";
        selectedNewPlTrackIds.clear();
        renderNewPlTrackPicker();
        showToast(`Created official Mazzi playlist "${name}"`);
        await loadPlaylists();
      } catch (err) {
        showToast(`Create failed: ${err.message}`);
      } finally {
        createPlBtn.disabled = false;
      }
    };
  }

  async function refreshAll() {
    if (!authenticated) return;
    await Promise.all([loadHealth(), loadMetrics(), loadTracks(), loadPlaylists(), loadJobs(), loadClients(), loadLogs(), loadSettings(), loadMoroccoArtists()]);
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
      void checkUpdates(true, false);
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
    const role = document.getElementById("newClientRole").value;
    const maxDevices = parseInt(document.getElementById("newClientMaxDev").value, 10);
    try {
      const c = await apiFetch("/api/clients", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name,
          role,
          maxDevices: Number.isNaN(maxDevices) ? 3 : maxDevices,
        }),
      });
      newClientName.value = "";
      showToast(`Added "${c.name}" (${c.role})`);
      await loadClients();
    } catch (err) {
      showToast(`Create failed: ${err.message}`);
    }
  };

  document.getElementById("closeEditModalBtn").onclick = closeEditClientModal;
  document.getElementById("cancelEditModalBtn").onclick = closeEditClientModal;
  document.getElementById("editClientForm").onsubmit = async (e) => {
    e.preventDefault();
    const id = document.getElementById("editClientId").value;
    const limitGB = parseFloat(document.getElementById("editClientLimitGB").value) || 0;
    const expDate = document.getElementById("editClientExpiry").value;
    const maxDev = parseInt(document.getElementById("editClientMaxDev").value, 10);
    try {
      await apiFetch(`/api/clients/${encodeURIComponent(id)}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          name: document.getElementById("editClientName").value.trim(),
          role: document.getElementById("editClientRole").value,
          note: document.getElementById("editClientNote").value.trim(),
          maxDevices: Number.isNaN(maxDev) ? 3 : maxDev,
          monthlyLimitBytes: Math.round(limitGB * (1024 ** 3)),
          expiresAt: expDate ? new Date(`${expDate}T23:59:59Z`).getTime() : 0,
          allowUpload: document.getElementById("editClientAllowUpload").checked,
        }),
      });
      closeEditClientModal();
      showToast("Member settings saved");
      await loadClients();
    } catch (err) {
      showToast(`Save failed: ${err.message}`);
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
      const prevType = apiKeyDisplay.type;
      apiKeyDisplay.type = "text";
      apiKeyDisplay.select();
      document.execCommand("copy");
      apiKeyDisplay.type = prevType;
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
      if (!document.getElementById("view-clients").hidden || !document.getElementById("view-overview").hidden) {
        void loadClients();
      }
    }
  }, 4000);

  // Auto-check for server updates every 4 hours
  setInterval(() => {
    if (authenticated) void checkUpdates(true, false);
  }, 4 * 60 * 60 * 1000);

  // Boot
  (async () => {
    try {
      await loadMe();
      showApp();
      await refreshAll();
      void checkUpdates(true, false);
    } catch {
      showLogin();
    }
  })();
})();
