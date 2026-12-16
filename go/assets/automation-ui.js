(function () {
  "use strict";

  var MGMT = "/v0/management/plugins/omc-workbuddy-oauth/automation";
  var CFG_PATH = "/v8/management/config/plugins/configs/omc-workbuddy-oauth";
  var AUTOMATION_CFG_PATH = CFG_PATH + "/automation";
  var MANUAL_KEY_STORE = "omc-workbuddy-automation-key";
  var PANEL_STORE_KEY = "cli-proxy-auth";
  var OBF_SEED = "cli-proxy-api-webui::secure-storage";
  var KEY_RE = /^[\x21-\x7E]+$/;

  var JOB_META = {
    checkin: { index: "01", name: "每日签到", short: "签到" },
    tasks: { index: "02", name: "任务中心", short: "任务中心" },
    growth: { index: "03", name: "成长中心福利", short: "成长福利" }
  };

  var state = {
    key: "",
    data: null,
    cfg: null,
    draft: null,
    dirty: false,
    busy: false,
    running: false,
    saving: false,
    lastUpdated: null,
    bannerTimer: null,
    refreshTimer: null,
    requestSeq: 0
  };

  function $(id) { return document.getElementById(id); }

  function el(tag, attrs) {
    var node = document.createElement(tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (key) {
        var value = attrs[key];
        if (value === undefined || value === null || value === false) return;
        if (key === "text") { node.textContent = String(value); return; }
        if (key === "class") { node.className = value; return; }
        if (key === "dataset") {
          Object.keys(value).forEach(function (k) { node.dataset[k] = String(value[k]); });
          return;
        }
        if (key.indexOf("on") === 0 && typeof value === "function") {
          node.addEventListener(key.slice(2).toLowerCase(), value);
          return;
        }
        if (key === "disabled" || key === "checked" || key === "hidden" || key === "open") {
          node[key] = !!value;
          return;
        }
        node.setAttribute(key, String(value));
      });
    }
    for (var i = 2; i < arguments.length; i++) appendChildren(node, arguments[i]);
    return node;
  }

  function appendChildren(node, child) {
    if (child === undefined || child === null || child === false) return;
    if (Array.isArray(child)) { child.forEach(function (c) { appendChildren(node, c); }); return; }
    if (child instanceof Node) { node.appendChild(child); return; }
    node.appendChild(document.createTextNode(String(child)));
  }

  function clear(node) {
    if (!node) return;
    while (node.firstChild) node.removeChild(node.firstChild);
  }

  function clone(value) { return value === undefined ? undefined : JSON.parse(JSON.stringify(value)); }
  function delay(ms) { return new Promise(function (resolve) { setTimeout(resolve, ms); }); }

  // ---- management key reuse -------------------------------------------------

  function xorDecode(payload, keyText) {
    var key = new TextEncoder().encode(keyText);
    var binary = atob(payload);
    var bytes = new Uint8Array(binary.length);
    for (var i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
    for (var j = 0; j < bytes.length; j++) bytes[j] ^= key[j % key.length];
    return new TextDecoder().decode(bytes);
  }

  function normalizeKeyValue(raw) {
    if (!raw) return "";
    var text = String(raw).trim();
    if (/^enc::v\d+::/.test(text)) return "";
    if (text === "null" || text === "undefined") return "";
    if (text.length > 1 && text.charAt(0) === '"' && text.charAt(text.length - 1) === '"') {
      try { text = JSON.parse(text); } catch (e) { /* keep */ }
    }
    if (typeof text !== "string") return "";
    text = text.trim();
    if (!text || text === "null" || text === "undefined" || !KEY_RE.test(text)) return "";
    return text;
  }

  function snapshotKey(text) {
    var snapshot = null;
    try { snapshot = JSON.parse(text); } catch (e) { return ""; }
    if (!snapshot || typeof snapshot !== "object") return "";
    var source = (snapshot.state && typeof snapshot.state === "object") ? snapshot.state : snapshot;
    return normalizeKeyValue(source.managementKey);
  }

  function panelStores() {
    var stores = [];
    try { if (window.localStorage) stores.push(window.localStorage); } catch (e) { /* ignore */ }
    try {
      if (window.parent && window.parent !== window && window.parent.localStorage && stores.indexOf(window.parent.localStorage) < 0) {
        stores.push(window.parent.localStorage);
      }
    } catch (e) { /* cross-origin parent */ }
    return stores;
  }

  function panelAuthKey() {
    var stores = panelStores();
    for (var s = 0; s < stores.length; s++) {
      var raw = "";
      try { raw = stores[s].getItem(PANEL_STORE_KEY) || ""; } catch (e) { continue; }
      if (!raw) continue;
      var match = /^enc::v(\d+)::/.exec(raw);
      if (!match) {
        var direct = snapshotKey(raw);
        if (direct) return direct;
        continue;
      }
      var version = match[1];
      if (version !== "1" && version !== "2") continue;
      var payload = raw.slice(match[0].length);
      var official = OBF_SEED + "|" + location.host;
      var keys = version === "1" ? [official + "|" + navigator.userAgent] : [official, OBF_SEED + "|v" + version + "|" + location.host];
      for (var k = 0; k < keys.length; k++) {
        try {
          var decoded = snapshotKey(xorDecode(payload, keys[k]));
          if (decoded) return decoded;
        } catch (e) { /* try next key */ }
      }
    }
    return "";
  }

  function sessionKey() {
    try { return normalizeKeyValue(sessionStorage.getItem(MANUAL_KEY_STORE)); } catch (e) { return ""; }
  }

  function activeKey() {
    return state.key || sessionKey() || panelAuthKey();
  }

  function rememberSessionKey(key) {
    try { sessionStorage.setItem(MANUAL_KEY_STORE, key); } catch (e) { /* ignore */ }
  }

  function forgetSessionKey() {
    try { sessionStorage.removeItem(MANUAL_KEY_STORE); } catch (e) { /* ignore */ }
  }

  // ---- API -----------------------------------------------------------------

  function AuthError(message, status) {
    this.name = "AuthError";
    this.message = message || "authentication required";
    this.status = status || 401;
  }
  AuthError.prototype = Object.create(Error.prototype);

  async function mgmtFetch(path, options) {
    var opts = options || {};
    var key = activeKey();
    if (!key) throw new AuthError("missing management key", 401);
    var headers = { "Accept": "application/json" };
    if (opts.body !== undefined) headers["Content-Type"] = "application/json";
    headers["Authorization"] = "Bearer " + key;
    var resp;
    try {
      resp = await fetch(path, {
        method: opts.method || "GET",
        headers: headers,
        body: opts.body,
        cache: "no-store",
        credentials: "same-origin"
      });
    } catch (e) {
      throw new Error("无法连接 CPA 管理接口");
    }
    if (resp.status === 401 || resp.status === 403) throw new AuthError("管理密钥无效或缺失（HTTP " + resp.status + "）", resp.status);
    var text = await resp.text();
    var data = null;
    if (text) { try { data = JSON.parse(text); } catch (e) { data = null; } }
    if (!resp.ok) {
      var msg = data && typeof data === "object" ? (data.message || data.error) : "";
      throw new Error(msg || ("HTTP " + resp.status));
    }
    return data;
  }

  // ---- UI helpers ----------------------------------------------------------

  function showBanner(kind, text, duration) {
    var node = $("banner");
    if (!node) return;
    if (state.bannerTimer) { clearTimeout(state.bannerTimer); state.bannerTimer = null; }
    clear(node);
    node.className = "banner " + (kind || "ok");
    node.textContent = text;
    node.hidden = false;
    var ms = duration === undefined ? 6000 : duration;
    if (ms > 0) {
      state.bannerTimer = setTimeout(function () { node.hidden = true; }, ms);
    }
  }

  function setBannerError(err) {
    if (err instanceof AuthError) {
      handleAuthLost(err.message);
      return;
    }
    showBanner("err", err && err.message ? err.message : "操作失败");
  }

  function setBusy(on) {
    state.busy = !!on;
    var bar = $("busyBar");
    if (bar) bar.classList.toggle("active", state.busy);
    updateControls();
  }

  function fmtDate(value, timezone) {
    if (!value) return "—";
    var date = new Date(value);
    if (isNaN(date.getTime())) return "—";
    try {
      return new Intl.DateTimeFormat("zh-CN", {
        timeZone: timezone || undefined,
        month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false
      }).format(date);
    } catch (e) {
      return date.toLocaleString();
    }
  }

  function fmtClock(value, timezone) {
    if (!value) return "—";
    var date = new Date(value);
    if (isNaN(date.getTime())) return "—";
    try {
      return new Intl.DateTimeFormat("zh-CN", {
        timeZone: timezone || undefined,
        hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false
      }).format(date);
    } catch (e) {
      return date.toLocaleTimeString();
    }
  }

  function statusMeta(status) {
    switch (status) {
      case "ok": return { label: "成功", cls: "badge-ok" };
      case "skipped": return { label: "跳过", cls: "badge-skipped" };
      case "partial": return { label: "部分成功", cls: "badge-partial" };
      case "failed": return { label: "失败", cls: "badge-failed" };
      default: return { label: "未运行", cls: "badge-none" };
    }
  }

  function statusBadge(status) {
    var meta = statusMeta(status);
    return el("span", { class: "badge " + meta.cls, text: meta.label });
  }

  function providerInfo(providerID) {
    var providers = (state.data && state.data.providers) || [];
    for (var i = 0; i < providers.length; i++) {
      if (providers[i].id === providerID) return providers[i];
    }
    return { id: providerID, name: "WorkBuddy", jobs: [] };
  }

  function providerJobs(providerID) {
    return providerInfo(providerID).jobs || [];
  }

  function jobStatus(providerID, jobID) {
    var jobs = providerJobs(providerID);
    for (var i = 0; i < jobs.length; i++) if (jobs[i].id === jobID) return jobs[i];
    return null;
  }

  function jobTitle(jobID, fallback) {
    var meta = JOB_META[jobID];
    var statusJob = jobStatus("workbuddy", jobID);
    return (statusJob && statusJob.name) || (meta && meta.name) || fallback || jobID;
  }

  function jobShort(jobID) {
    var meta = JOB_META[jobID];
    return (meta && meta.short) || jobTitle(jobID);
  }

  function fmtNumber(value) {
    if (value === undefined || value === null || value === "") return "—";
    var n = Number(value);
    if (!isFinite(n)) return "—";
    return n.toLocaleString("zh-CN", { maximumFractionDigits: 2 });
  }

  function scheduleText(job) {
    if (!job) return "未配置";
    var text = job.schedule || "";
    if (text.indexOf("every ") === 0) return "每 " + text.slice(6);
    return "每日 " + text.split(",").join(" · ");
  }

  // ---- load / drag / save --------------------------------------------------

  function initDraft() {
    var cfg = state.cfg || {};
    var providersCfg = cfg.providers || {};
    var wbCfg = providersCfg.workbuddy || {};
    var jobsCfg = wbCfg.jobs || {};
    var draft = {
      enabled: cfg.enabled !== undefined ? !!cfg.enabled : !!(state.data && state.data.enabled),
      timezone: cfg.timezone || (state.data && state.data.timezone) || "Asia/Shanghai",
      run_on_start: cfg.run_on_start !== undefined ? !!cfg.run_on_start : true,
      account_delay: cfg.account_delay || (state.data && state.data.account_delay) || "2s",
      jobs: {}
    };
    providerJobs("workbuddy").forEach(function (job) {
      var jc = jobsCfg[job.id] || {};
      var at = "";
      if (Array.isArray(jc.at)) at = jc.at.join(",");
      else if (typeof jc.at === "string") at = jc.at;
      else if (job.schedule && job.schedule.indexOf("every ") !== 0) at = job.schedule;
      draft.jobs[job.id] = {
        enabled: jc.enabled !== undefined ? !!jc.enabled : job.enabled !== false,
        at: at,
        interval: jc.interval || ""
      };
    });
    state.draft = draft;
    state.dirty = false;
  }

  function buildAutomationPayload() {
    var base = state.cfg ? clone(state.cfg) : {};
    base.enabled = !!state.draft.enabled;
    base.timezone = String(state.draft.timezone || "").trim();
    base.run_on_start = !!state.draft.run_on_start;
    base.account_delay = String(state.draft.account_delay || "").trim();
    if (state.cfg && state.cfg.state_dir !== undefined) base.state_dir = state.cfg.state_dir;
    base.providers = base.providers || {};
    var wb = base.providers.workbuddy || (base.providers.workbuddy = { enabled: true, jobs: {} });
    if (wb.enabled === undefined) wb.enabled = true;
    wb.jobs = wb.jobs || {};
    providerJobs("workbuddy").forEach(function (job) {
      var dj = state.draft.jobs[job.id];
      if (!dj) return;
      var jc = wb.jobs[job.id] || (wb.jobs[job.id] = {});
      jc.enabled = !!dj.enabled;
      if (!dj.interval) {
        var at = String(dj.at || "").split(",").map(function (s) { return s.trim(); }).filter(Boolean);
        if (at.length > 0) jc.at = at.join(",");
        else delete jc.at;
        delete jc.interval;
      }
    });
    return base;
  }

  function validClockList(raw) {
    var parts = String(raw || "").split(",");
    var count = 0;
    for (var i = 0; i < parts.length; i++) {
      var s = parts[i].trim();
      if (!s) continue;
      if (!/^([01]?\d|2[0-3]):[0-5]\d$/.test(s)) return false;
      count++;
    }
    return count > 0;
  }

  function markDirty() {
    state.dirty = true;
    var hint = $("dirtyHint");
    if (hint) hint.hidden = false;
    var btn = $("btnReloadDraft");
    if (btn) btn.disabled = false;
  }

  async function loadAll(options) {
    var opts = options || {};
    var silent = !!opts.silent;
    if (!activeKey()) { showGate(); return false; }
    if (silent && state.dirty) return false;
    if (!silent) setBusy(true);
    var seq = ++state.requestSeq;
    try {
      var status = await mgmtFetch(MGMT);
      if (seq !== state.requestSeq) return false;
      state.data = status;
      try {
        var cfgDoc = await mgmtFetch(CFG_PATH);
        if (seq !== state.requestSeq) return false;
        state.cfg = cfgDoc && cfgDoc.automation ? cfgDoc.automation : null;
      } catch (cfgErr) {
        if (cfgErr instanceof AuthError) throw cfgErr;
        state.cfg = null;
      }
      if (seq !== state.requestSeq) return false;
      if (!state.dirty || !silent) initDraft();
      state.lastUpdated = new Date();
      showContent();
      renderAll();
      return true;
    } catch (err) {
      if (err instanceof AuthError) {
        handleAuthLost(err.message);
        return false;
      }
      if (!silent) showBanner("err", "读取失败：" + (err.message || "未知错误"));
      return false;
    } finally {
      if (!silent) setBusy(false);
    }
  }

  function showGate(message) {
    var gate = $("keyGate");
    var app = $("appContent");
    if (gate) gate.hidden = false;
    if (app) app.hidden = true;
    var pill = $("masterPill");
    if (pill) { pill.className = "pill pill-muted"; pill.textContent = "需要管理密钥"; }
    var runBtn = $("btnRunAll");
    if (runBtn) runBtn.disabled = true;
    if (message) showBanner("err", message, 8000);
  }

  function showContent() {
    var gate = $("keyGate");
    var app = $("appContent");
    if (gate) gate.hidden = true;
    if (app) app.hidden = false;
  }

  function handleAuthLost(message) {
    state.requestSeq++;
    state.key = "";
    state.data = null;
    forgetSessionKey();
    showGate(message || "管理密钥无效或已失效，请重新输入");
  }

  async function saveSchedule() {
    if (state.saving || state.running || !state.data || !state.draft) return;
    if (!state.cfg) { showBanner("err", "未读取到完整插件配置，无法保存，请刷新后重试"); return; }
    var draft = state.draft;
    if (!String(draft.timezone || "").trim()) { showBanner("err", "时区不能为空"); return; }
    if (!String(draft.account_delay || "").trim()) { showBanner("err", "账号间隔不能为空"); return; }
    var jobIds = Object.keys(draft.jobs || {});
    for (var i = 0; i < jobIds.length; i++) {
      var dj = draft.jobs[jobIds[i]];
      if (!dj.interval && !validClockList(dj.at)) {
        showBanner("err", "「" + jobTitle(jobIds[i]) + "」时间格式无效，请使用 HH:MM（可逗号分隔多个时间）");
        return;
      }
    }
    state.saving = true;
    setBusy(true);
    try {
      var payload = buildAutomationPayload();
      await mgmtFetch(AUTOMATION_CFG_PATH, { method: "PUT", body: JSON.stringify(payload) });
      state.dirty = false;
      var hint = $("dirtyHint");
      if (hint) hint.hidden = true;
      showBanner("ok", "调度已保存，正在热重载插件…", 0);
      await delay(1300);
      await loadAll({ silent: false });
      showBanner("ok", "调度配置已生效");
    } catch (err) {
      setBannerError(err);
    } finally {
      state.saving = false;
      setBusy(false);
    }
  }

  function summarizeOutcomes(results) {
    var counts = { ok: 0, skipped: 0, partial: 0, failed: 0 };
    results.forEach(function (r) {
      if (counts[r.status] !== undefined) counts[r.status]++;
      else counts.failed++;
    });
    var parts = [];
    if (counts.ok) parts.push(counts.ok + " 成功");
    if (counts.skipped) parts.push(counts.skipped + " 跳过");
    if (counts.partial) parts.push(counts.partial + " 部分成功");
    if (counts.failed) parts.push(counts.failed + " 失败");
    var scope = "";
    if (results.length === 1) {
      var r = results[0];
      scope = (r.account && r.account.label ? r.account.label + " · " : "") + jobTitle(r.job) + "：";
    }
    return scope + "共执行 " + results.length + " 项" + (parts.length ? "（" + parts.join("，") + "）" : "");
  }

  async function runJobs(filter) {
    if (state.running || state.saving) return;
    if (!state.key) { var key = activeKey(); if (key) state.key = key; }
    if (!activeKey()) { showGate(); return; }
    state.running = true;
    setBusy(true);
    try {
      var resp = await mgmtFetch(MGMT + "/run", { method: "POST", body: JSON.stringify(filter || {}) });
      var results = (resp && resp.results) || [];
      var failed = resp && typeof resp.failed === "number" ? resp.failed : 0;
      showBanner(failed > 0 ? "warn" : "ok", summarizeOutcomes(results) + "，正在刷新状态…", 0);
      await loadAll({ silent: true });
      showBanner(failed > 0 ? "warn" : "ok", summarizeOutcomes(results));
    } catch (err) {
      setBannerError(err);
    } finally {
      state.running = false;
      setBusy(false);
    }
  }

  function updateControls() {
    var busy = state.busy || state.saving || state.running;
    var runAll = $("btnRunAll");
    if (runAll) {
      runAll.disabled = busy || !state.data;
      runAll.classList.toggle("loading", state.running);
    }
    var saveBtn = $("btnSave");
    if (saveBtn) saveBtn.disabled = busy || !state.data || !state.draft;
    var reloadBtn = $("btnReloadDraft");
    if (reloadBtn) reloadBtn.disabled = busy || !state.data || !state.dirty;
    var refreshBtn = $("btnRefresh");
    if (refreshBtn) refreshBtn.disabled = state.busy || state.saving;
    var buttons = document.querySelectorAll("[data-run-btn]");
    for (var i = 0; i < buttons.length; i++) buttons[i].disabled = busy || !state.data;
    var switchInputs = document.querySelectorAll("[data-draft-field]");
    for (var j = 0; j < switchInputs.length; j++) switchInputs[j].disabled = state.busy || state.saving || state.running || !state.data;
  }

  // ---- rendering -----------------------------------------------------------

  function renderAll() {
    renderMasterPill();
    renderStats();
    renderSchedulerControls();
    renderJobCards();
    renderAccounts();
    renderRuns();
    var hint = $("dirtyHint");
    if (hint) hint.hidden = !state.dirty;
    var last = $("lastRefresh");
    if (last) last.textContent = state.lastUpdated ? "更新于 " + fmtClock(state.lastUpdated) : "";
    updateControls();
  }

  function renderMasterPill() {
    var pill = $("masterPill");
    if (!pill || !state.data) return;
    if (!state.data.enabled) {
      pill.className = "pill pill-off";
      pill.textContent = "自动调度已关闭";
    } else if (state.data.loop_running) {
      pill.className = "pill pill-live";
      pill.textContent = "调度运行中";
    } else {
      pill.className = "pill pill-warn";
      pill.textContent = "已开启 · 循环未启动";
    }
  }

  function earliestNextRun(timezone) {
    var earliest = null;
    providerJobs("workbuddy").forEach(function (job) {
      if (job.next_run) {
        var d = new Date(job.next_run);
        if (!isNaN(d.getTime()) && (!earliest || d < earliest)) earliest = d;
      }
    });
    ((state.data && state.data.accounts) || []).forEach(function (account) {
      if (account.provider !== "workbuddy") return;
      Object.keys(account.jobs || {}).forEach(function (jobID) {
        var item = account.jobs[jobID];
        if (item && item.next_run) {
          var d = new Date(item.next_run);
          if (!isNaN(d.getTime()) && (!earliest || d < earliest)) earliest = d;
        }
      });
    });
    return earliest ? fmtDate(earliest.toISOString(), timezone) : "—";
  }

  function renderStats() {
    var root = $("statGrid");
    clear(root);
    if (!state.data) return;
    var tz = state.data.timezone || "Asia/Shanghai";
    var accounts = (state.data.accounts || []).filter(function (a) { return a.provider === "workbuddy"; });
    var disabled = accounts.filter(function (a) { return a.disabled; }).length;
    var enabled = accounts.length - disabled;
    var runs = state.data.last_runs || [];
    var counts = { ok: 0, skipped: 0, partial: 0, failed: 0 };
    runs.slice(0, 20).forEach(function (r) { if (counts[r.status] !== undefined) counts[r.status]++; });
    var latest = runs.length ? fmtDate(runs[0].finished_at || runs[0].started_at, tz) : "—";
    var loopText = state.data.enabled ? (state.data.loop_running ? "运行中" : "已开启") : "已关闭";
    var statItems = [
      {
        label: "AUTOMATION",
        value: loopText,
        valueClass: "",
        sub: "时区 " + tz + (state.data.run_on_start ? " · 启动补跑开" : " · 启动补跑关")
      },
      {
        label: "NEXT RUN",
        value: earliestNextRun(tz),
        valueClass: "mono",
        sub: "距离下一次计划执行"
      },
      {
        label: "ACCOUNTS",
        value: String(accounts.length),
        valueClass: "mono",
        sub: accounts.length ? (enabled + " 个启用 · " + disabled + " 个停用") : "尚未检测到 WorkBuddy 凭证"
      },
      {
        label: "RECENT ACTIVITY",
        value: latest,
        valueClass: "mono",
        sub: runs.length ? ("成功 " + counts.ok + " · 跳过 " + counts.skipped + " · 失败 " + (counts.failed + counts.partial)) : "尚无执行记录"
      }
    ];
    statItems.forEach(function (item) {
      root.appendChild(el("article", { class: "stat" },
        el("div", { class: "stat-label", text: item.label }),
        el("div", { class: "stat-value " + (item.valueClass || ""), text: item.value }),
        el("div", { class: "stat-sub", text: item.sub })
      ));
    });
  }

  function makeSwitch(checked, ariaLabel, onChange) {
    var input = el("input", { type: "checkbox", "aria-label": ariaLabel, checked: !!checked });
    input.dataset.draftField = "1";
    input.addEventListener("change", function () { onChange(input.checked); });
    return el("label", { class: "switch" }, input, el("span", { class: "switch-track" }));
  }

  function renderSchedulerControls() {
    var root = $("schedulerControls");
    clear(root);
    var draft = state.draft;
    if (!draft) return;

    var autoStateText = el("span", { text: draft.enabled ? "启用后台定时执行" : "当前已停用（仍可手动运行）" });
    var autoControl = el("div", { class: "control" },
      el("label", { text: "自动调度" }),
      el("div", { class: "switch-line" },
        makeSwitch(draft.enabled, "启用自动调度", function (checked) {
          draft.enabled = checked;
          autoStateText.textContent = checked ? "启用后台定时执行" : "当前已停用（仍可手动运行）";
          markDirty();
        }),
        autoStateText
      )
    );

    var tzInput = el("input", { type: "text", value: draft.timezone, placeholder: "Asia/Shanghai", spellcheck: "false" });
    tzInput.dataset.draftField = "1";
    tzInput.addEventListener("input", function () { draft.timezone = tzInput.value; markDirty(); });
    var tzControl = el("div", { class: "control" },
      el("label", { text: "时区" }),
      tzInput
    );

    var delayInput = el("input", { type: "text", value: draft.account_delay, placeholder: "2s", spellcheck: "false" });
    delayInput.dataset.draftField = "1";
    delayInput.addEventListener("input", function () { draft.account_delay = delayInput.value; markDirty(); });
    var delayControl = el("div", { class: "control" },
      el("label", { text: "账号间隔" }),
      delayInput
    );

    var startStateText = el("span", { text: draft.run_on_start ? "启动时补跑今日未完成任务" : "启动时不补跑过期任务" });
    var startControl = el("div", { class: "control" },
      el("label", { text: "启动补跑" }),
      el("div", { class: "switch-line" },
        makeSwitch(draft.run_on_start, "启动时补跑", function (checked) {
          draft.run_on_start = checked;
          startStateText.textContent = checked ? "启动时补跑今日未完成任务" : "启动时不补跑过期任务";
          markDirty();
        }),
        startStateText
      )
    );

    root.appendChild(autoControl);
    root.appendChild(tzControl);
    root.appendChild(delayControl);
    root.appendChild(startControl);
  }

  function previewScheduleText(dj) {
    if (!dj) return "未配置";
    if (dj.interval) return "每 " + dj.interval;
    var parts = String(dj.at || "").split(",").map(function (s) { return s.trim(); }).filter(Boolean);
    if (!parts.length) return "未设置时间";
    return "每日 " + parts.join(" · ");
  }

  function renderJobCards() {
    var root = $("jobCards");
    clear(root);
    var draft = state.draft;
    if (!draft) return;
    var jobs = providerJobs("workbuddy");
    if (!jobs.length) {
      root.appendChild(el("div", { class: "empty", text: "当前插件未注册可显示的自动化任务" }));
      return;
    }
    jobs.forEach(function (job, idx) {
      var meta = JOB_META[job.id] || { index: String(idx + 1).padStart(2, "0"), name: job.name || job.id };
      var dj = draft.jobs[job.id] || (draft.jobs[job.id] = { enabled: true, at: "", interval: "" });
      var statusJob = jobStatus("workbuddy", job.id);
      var lastRun = null;
      (state.data.last_runs || []).some(function (rec) {
        if (rec.provider === "workbuddy" && rec.job === job.id) { lastRun = rec; return true; }
        return false;
      });
      var previewNode = el("div", { class: "big-time", text: previewScheduleText(dj) });
      var stateLabel = el("span", { text: dj.enabled ? "已启用" : "已停用" });
      var nextSub = state.data.enabled && dj.enabled
        ? "下次计划：" + fmtDate(statusJob && statusJob.next_run, state.data.timezone)
        : "调度未启用，可手动运行";
      if (lastRun) {
        nextSub += " · 最近：" + statusMeta(lastRun.status).label + " " + fmtDate(lastRun.finished_at, state.data.timezone);
      }

      var scheduleBox = el("div", { class: "job-schedule" },
        previewNode,
        el("div", { class: "sub", text: nextSub })
      );

      var editNode;
      if (dj.interval) {
        editNode = el("div", { class: "sub", text: "当前为固定间隔模式（每 " + dj.interval + "），可在插件 YAML 配置中调整。" });
      } else {
        var atInput = el("input", { type: "text", value: dj.at, placeholder: "08:40,20:40", spellcheck: "false", "aria-label": jobTitle(job.id) + " 每日时间" });
        atInput.dataset.draftField = "1";
        atInput.addEventListener("input", function () {
          dj.at = atInput.value;
          previewNode.textContent = previewScheduleText(dj);
          markDirty();
        });
        editNode = el("div", { class: "job-edit" },
          el("div", { class: "field" },
            el("label", { text: "每日时间（HH:MM，可逗号分隔）" }),
            atInput
          )
        );
      }

      var switchControl = makeSwitch(dj.enabled, "启用 " + jobTitle(job.id), function (checked) {
        dj.enabled = checked;
        stateLabel.textContent = checked ? "已启用" : "已停用";
        markDirty();
      });

      var runBtn = el("button", { class: "btn btn-primary btn-sm", type: "button", dataset: { runBtn: "1" } },
        el("span", { class: "btn-icon", text: "▶" }),
        el("span", { text: "立即运行" })
      );
      runBtn.addEventListener("click", function () { runJobs({ provider: "workbuddy", job: job.id }); });

      var card = el("article", { class: "job-card" },
        el("div", { class: "job-index", text: meta.index }),
        el("div", { class: "job-top" },
          el("div", {},
            el("div", { class: "job-name", text: jobTitle(job.id) }),
            el("div", { class: "job-id", text: (job.id || "").toUpperCase() })
          )
        ),
        el("p", { class: "job-desc", text: job.description || "按计划自动执行该任务。" }),
        scheduleBox,
        editNode,
        el("div", { class: "job-actions" },
          el("span", { class: "toggle-label" }, switchControl, stateLabel),
          runBtn
        )
      );
      root.appendChild(card);
    });
  }

  function detailChip(label, value) {
    if (value === undefined || value === null || value === "") return null;
    return el("span", { class: "chip" }, el("strong", { text: label }), " " + value);
  }

  function isSet(value) { return value !== undefined && value !== null && value !== ""; }

  function taskProgressTasks(pending) {
    var list = el("ul", { class: "detail-list" });
    pending.forEach(function (task) {
      var current = Number(task.current || 0);
      var target = Number(task.target || 0);
      var ratio = target > 0 ? Math.max(0, Math.min(100, Math.round(current / target * 100))) : 0;
      var reward = [];
      if (Number(task.reward_credit || 0) > 0) reward.push("+" + fmtNumber(task.reward_credit) + " 积分");
      if (Number(task.reward_energy || 0) > 0) reward.push("+" + fmtNumber(task.reward_energy) + " 能量");
      var metaParts = [];
      if (target > 0) metaParts.push("进度 " + current + " / " + target);
      else metaParts.push("待开始");
      if (reward.length) metaParts.push("奖励 " + reward.join(" / "));
      if (task.valid_end) metaParts.push("截止 " + task.valid_end);
      var li = el("li", { class: "task-item" },
        el("div", { class: "task-head" },
          el("span", { class: "task-title", text: task.title || task.task_code || "任务" }),
          el("span", { class: "task-code", text: task.task_code || "" })
        ),
        el("div", { class: "task-meta", text: metaParts.join(" · ") })
      );
      if (target > 0) {
        var bar = el("span", {});
        bar.style.width = ratio + "%";
        li.appendChild(el("div", { class: "progress" }, bar));
      }
      list.appendChild(li);
    });
    return list;
  }

  function stringList(title, items, cls, prefix) {
    if (!Array.isArray(items) || !items.length) return null;
    var list = el("ul", { class: "detail-list" });
    items.forEach(function (item) {
      var text = typeof item === "string" ? item : JSON.stringify(item);
      list.appendChild(el("li", { class: cls || "", text: (prefix || "") + text }));
    });
    return el("div", {},
      el("div", { class: "eyebrow", text: title }),
      list
    );
  }

  function renderDetails(record, jobID) {
    var details = record && record.details;
    if (!details || typeof details !== "object") return null;
    var body = el("div", { class: "detail-body" });
    var chips = [];
    var known = {};
    function chip(label, value) {
      var node = detailChip(label, value);
      if (node) chips.push(node);
    }
    if (jobID === "checkin") {
      known = { already_checked_in: 1, credits_gained: 1, streak_days: 1, total_credits: 1, today_credit: 1, has_total: 1 };
      if (details.already_checked_in) chip("状态", "今日已签到");
      if (isSet(details.credits_gained)) chip("本次积分", "+" + fmtNumber(details.credits_gained));
      if (isSet(details.today_credit)) chip("今日积分", fmtNumber(details.today_credit));
      if (isSet(details.streak_days) && Number(details.streak_days) > 0) chip("连续签到", fmtNumber(details.streak_days) + " 天");
      if (isSet(details.total_credits) && Number(details.total_credits) > 0) chip("累计积分", fmtNumber(details.total_credits));
    } else if (jobID === "tasks") {
      known = { accepted: 1, claimed: 1, already_claimed: 1, credits_gained: 1, energy_gained: 1, pending: 1, failures: 1, warnings: 1, completed: 1 };
      chip("接单", fmtNumber(details.accepted || 0));
      chip("本轮领奖", fmtNumber(details.claimed || 0));
      if (Number(details.already_claimed || 0) > 0) chip("已领过", fmtNumber(details.already_claimed));
      if (Number(details.credits_gained || 0) > 0) chip("新增积分", "+" + fmtNumber(details.credits_gained));
      if (Number(details.energy_gained || 0) > 0) chip("新增能量", "+" + fmtNumber(details.energy_gained));
    } else if (jobID === "growth") {
      known = { credits_gained: 1, energy_gained: 1, makeup: 1, lottery_draws: 1, redeemed: 1, actions: 1, warnings: 1, travel: 1 };
      if (Number(details.credits_gained || 0) > 0) chip("新增积分", "+" + fmtNumber(details.credits_gained));
      if (Number(details.energy_gained || 0) > 0) chip("新增能量", "+" + fmtNumber(details.energy_gained));
      if (details.makeup) chip("补签日期", details.makeup);
      if (Number(details.lottery_draws || 0) > 0) chip("抽奖次数", fmtNumber(details.lottery_draws));
      if (Array.isArray(details.redeemed) && details.redeemed.length) chip("连登兑换", details.redeemed.join(" / "));
      if (details.travel && typeof details.travel === "object") {
        var travel = details.travel;
        var travelText = travel.state === "traveling" ? "旅行中" : (travel.state === "idle" ? "空闲" : (travel.state || ""));
        if (travelText) chip("Buddy 旅行", travelText);
        if (Number(travel.reward_credit || 0) > 0) chip("旅行奖励", "+" + fmtNumber(travel.reward_credit));
      }
    }
    if (chips.length) body.appendChild(el("div", { class: "detail-chips" }, chips));

    if (Array.isArray(details.pending) && details.pending.length) {
      body.appendChild(el("div", {},
        el("div", { class: "eyebrow", text: "待完成任务 / 待领奖 · " + details.pending.length }),
        taskProgressTasks(details.pending)
      ));
    }
    if (Array.isArray(details.actions) && details.actions.length) {
      body.appendChild(stringList("本轮动作", details.actions, "", "· "));
    }
    if (Array.isArray(details.completed) && details.completed.length) {
      body.appendChild(stringList("任务动作", details.completed, "", "· "));
    }
    if (Array.isArray(details.failures) && details.failures.length) {
      body.appendChild(stringList("失败项", details.failures, "err", "失败 · "));
    }
    if (Array.isArray(details.warnings) && details.warnings.length) {
      body.appendChild(stringList("提示", details.warnings, "warn", "提示 · "));
    }

    var extras = [];
    Object.keys(details).forEach(function (key) {
      if (known[key]) return;
      var value = details[key];
      if (value === null || value === undefined || typeof value === "object") return;
      if (!isSet(value)) return;
      var label = key.replace(/_/g, " ");
      extras.push(detailChip(label, typeof value === "boolean" ? (value ? "是" : "否") : fmtNumber(value) === String(value) && typeof value === "number" ? fmtNumber(value) : String(value)));
    });
    if (extras.length) body.appendChild(el("div", { class: "detail-chips" }, extras));
    return body.childNodes.length ? body : null;
  }

  function accountInitial(account) {
    var name = String(account.label || account.name || account.auth_id || "?").trim();
    return name ? name.charAt(0).toUpperCase() : "?";
  }

  function renderAccounts() {
    var root = $("accountList");
    clear(root);
    if (!state.data) return;
    var tz = state.data.timezone || "Asia/Shanghai";
    var accounts = (state.data.accounts || []).filter(function (a) { return a.provider === "workbuddy"; });
    var hint = $("accountHint");
    if (hint) hint.textContent = accounts.length ? (accounts.length + " 个账号 · 支持单账号/单任务手动运行") : "";
    if (!accounts.length) {
      root.appendChild(el("div", { class: "empty", text: "尚未检测到 WorkBuddy 凭证。请先在 OAuth 页面完成 WorkBuddy 授权。" }));
      return;
    }
    var jobs = providerJobs("workbuddy");
    accounts.forEach(function (account) {
      var accountFilter = account.auth_id || account.label || account.name || "";
      var runAccountBtn = el("button", { class: "btn btn-ghost btn-sm", type: "button", dataset: { runBtn: "1" } },
        el("span", { class: "btn-icon", text: "▶" }),
        el("span", { text: "运行全部" })
      );
      runAccountBtn.addEventListener("click", function () { runJobs({ provider: "workbuddy", account: accountFilter }); });

      var headerBadges = [];
      if (account.disabled) headerBadges.push(el("span", { class: "badge badge-none", text: "已停用" }));

      var header = el("div", { class: "account-head" },
        el("div", { class: "account-id" },
          el("div", { class: "avatar", text: accountInitial(account) }),
          el("div", {},
            el("div", { class: "account-name", text: account.label || account.name || account.auth_id || "WorkBuddy 账号" }),
            el("div", { class: "account-file", text: account.auth_id || account.auth_index || "" })
          )
        ),
        el("div", { class: "account-badges" }, headerBadges, runAccountBtn)
      );

      var jobsBox = el("div", { class: "account-jobs" });
      jobs.forEach(function (job) {
        var item = (account.jobs && account.jobs[job.id]) || {};
        var last = item.last || null;
        var runOne = el("button", { class: "btn btn-ghost btn-sm row-run", type: "button", dataset: { runBtn: "1" }, title: "单独运行 " + jobTitle(job.id) + " (" + (account.label || accountFilter) + ")" },
          el("span", { text: "运行" })
        );
        runOne.addEventListener("click", function () {
          runJobs({ provider: "workbuddy", job: job.id, account: accountFilter });
        });
        var metaText = item.schedule || "";
        if (item.next_run) metaText += (metaText ? " · " : "") + "下次 " + fmtDate(item.next_run, tz);
        var summaryText = last ? (last.summary || last.error || statusMeta(last.status).label) : "尚无执行记录";
        var timeText = last
          ? ("执行于 " + fmtDate(last.finished_at || last.started_at, tz) + (last.attempts ? " · 尝试 " + last.attempts + " 次" : ""))
          : "等待首次调度";
        var mainRow = el("div", { class: "job-row-main" },
          el("div", {},
            el("div", { class: "row-job-title", text: jobTitle(job.id) }),
            el("div", { class: "row-job-meta", text: metaText })
          ),
          statusBadge(last && last.status),
          el("div", { class: "row-summary" },
            el("div", { text: summaryText }),
            el("div", { class: "row-time", text: timeText })
          ),
          el("div", { class: "row-actions" }, runOne)
        );
        var row = el("div", { class: "job-row" }, mainRow);
        var detailsNode = renderDetails(last, job.id);
        if (detailsNode) {
          var pendingCount = last && last.details && Array.isArray(last.details.pending) ? last.details.pending.length : 0;
          var summaryLabel = "查看详情" + (pendingCount ? " · 待办 " + pendingCount : "");
          row.appendChild(el("details", { class: "row-details" },
            el("summary", { text: summaryLabel }),
            detailsNode
          ));
        }
        jobsBox.appendChild(row);
      });
      root.appendChild(el("article", { class: "account-card" + (account.disabled ? " disabled" : "") }, header, jobsBox));
    });
  }

  function renderRuns() {
    var body = $("runTableBody");
    clear(body);
    if (!state.data) return;
    var tz = state.data.timezone || "Asia/Shanghai";
    var runs = state.data.last_runs || [];
    if (!runs.length) {
      body.appendChild(el("tr", {}, el("td", { colspan: "6", class: "empty", text: "暂无执行记录，点击上方“运行全部任务”开始第一轮。" })));
      return;
    }
    runs.slice(0, 30).forEach(function (rec) {
      var summary = rec.summary || rec.error || "—";
      body.appendChild(el("tr", {},
        el("td", { class: "time", text: fmtDate(rec.finished_at || rec.started_at, tz) }),
        el("td", { class: "account", text: rec.account || "—" }),
        el("td", { text: jobTitle(rec.job, rec.job) }),
        el("td", {}, statusBadge(rec.status)),
        el("td", { class: "summary", text: summary }),
        el("td", { class: "num", text: Number(rec.credits || 0) > 0 ? "+" + fmtNumber(rec.credits) : "—" })
      ));
    });
  }

  async function submitKey(event) {
    if (event) event.preventDefault();
    var input = $("keyInput");
    var key = normalizeKeyValue(input ? input.value : "");
    if (!key) {
      showBanner("err", "请输入有效的 CPA 管理密钥（仅可见 ASCII 字符）");
      return;
    }
    state.key = key;
    rememberSessionKey(key);
    if (input) input.value = "";
    var ok = await loadAll({ silent: false });
    if (ok) showBanner("ok", "已连接到 CPA 管理接口");
  }

  function bindEvents() {
    var keyForm = $("keyForm");
    if (keyForm) keyForm.addEventListener("submit", submitKey);

    var refreshBtn = $("btnRefresh");
    if (refreshBtn) {
      refreshBtn.addEventListener("click", async function () {
        if (state.dirty && !window.confirm("有未保存的调度修改，确定刷新并丢弃吗？")) return;
        var ok = await loadAll({ silent: false });
        if (ok) showBanner("ok", "状态已刷新");
      });
    }

    var runAllBtn = $("btnRunAll");
    if (runAllBtn) runAllBtn.addEventListener("click", function () { runJobs({ provider: "workbuddy" }); });

    var saveBtn = $("btnSave");
    if (saveBtn) saveBtn.addEventListener("click", function () { saveSchedule(); });

    var reloadBtn = $("btnReloadDraft");
    if (reloadBtn) {
      reloadBtn.addEventListener("click", function () {
        if (!state.data) return;
        initDraft();
        renderAll();
        showBanner("ok", "已还原为当前已保存配置");
      });
    }
  }

  async function init() {
    bindEvents();
    var initial = sessionKey() || panelAuthKey();
    if (initial) {
      state.key = initial;
      var ok = await loadAll({ silent: false });
      if (!ok && activeKey()) showGate("无法读取自动化状态，请检查 CPA 服务与密钥");
    } else {
      showGate();
    }
    state.refreshTimer = setInterval(function () {
      if (document.hidden) return;
      if (!activeKey() || !state.data) return;
      if (state.busy || state.running || state.saving || state.dirty) return;
      loadAll({ silent: true });
    }, 20000);
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
