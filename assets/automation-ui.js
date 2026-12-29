(function () {
  "use strict";

  var MGMT = "/v0/management/plugins/omc-free-tier/automation";
  var MODELS_PATH = "/v0/management/plugins/omc-free-tier/models";
  var MODELS_TEST_PATH = "/v0/management/plugins/omc-free-tier/models/test";
  var MODELS_BUSY_PATH = "/v0/management/plugins/omc-free-tier/models/busy";
  var OBSERVABILITY_PATH = "/v0/management/plugins/omc-free-tier/observability";
  var OBSERVABILITY_RELEASE_PATH = "/v0/management/plugins/omc-free-tier/observability/release-restriction";
  var SENSENOVA_ACCOUNTS_PATH = "/v0/management/plugins/omc-free-tier/sensenova/accounts";
  var MODELSCOPE_ACCOUNTS_PATH = "/v0/management/plugins/omc-free-tier/modelscope/accounts";
  var OPENCODE_GO_ACCOUNTS_PATH = "/v0/management/plugins/omc-free-tier/opencode-go/accounts";
  var CREDENTIALS_PATH = "/v8/management/credentials";
  var CREDENTIAL_STATUS_PATH = "/v8/management/credentials/status";
  var CREDENTIAL_REFRESH_PATH = "/v8/management/credentials/refresh";
  var OAUTH_START_PATH = "/v8/management/oauth/auth-url";
  var OAUTH_STATUS_PATH = "/v8/management/oauth/status";
  var OAUTH_SESSION_PATH = "/v8/management/oauth/session";
  var CFG_PATH = "/v8/management/config/plugins/configs/omc-free-tier";
  var AUTOMATION_CFG_PATH = CFG_PATH + "/automation";
  var MANUAL_KEY_STORE = "omc-free-tier-automation-key";
  var THEME_STORE = "omc-console-theme";
  var PANEL_STORE_KEY = "cli-proxy-auth";
  var OBF_SEED = "cli-proxy-api-webui::secure-storage";
  var KEY_RE = /^[\x21-\x7E]+$/;

  var PROVIDERS = {
    "workbuddy": {
      id: "workbuddy",
      name: "WorkBuddy",
      region: "中国版",
      logo: "workbuddy.svg",
      auth: "oauth",
      authLabel: "OAuth 登录",
      multi: true,
      description: "中国版 OAuth 授权，支持添加多个账号，并可使用 WorkBuddy 云端自动化。"
    },
    "workbuddy-ai": {
      id: "workbuddy-ai",
      name: "WorkBuddy AI",
      region: "国际版",
      logo: "codebuddy-color.svg",
      auth: "oauth",
      authLabel: "OAuth 登录",
      multi: true,
      description: "国际版 OAuth 授权，支持添加多个账号；个人账号支持每日签到领积分。"
    },
    "sensenova": {
      id: "sensenova",
      name: "SenseNova",
      region: "公测免费",
      logo: "sensenova.png",
      auth: "api_key",
      authLabel: "API Key",
      multi: true,
      description: "使用 SenseNova API Key，支持配置多个 Key；每个不同 Key 保存为独立凭证。"
    },
    "modelscope": {
      id: "modelscope",
      name: "ModelScope",
      region: "API-Inference",
      logo: "modelscope.svg",
      auth: "api_key",
      authLabel: "Access Token",
      multi: true,
      description: "使用 ModelScope 访问令牌调用 API-Inference；每个不同令牌保存为独立凭证。"
    },
    "opencode-zen-free": {
      id: "opencode-zen-free",
      name: "OpenCode Zen Free",
      region: "免密公共凭证",
      logo: "zen.png",
      auth: "keyless",
      authLabel: "免密凭证",
      multi: false,
      description: "免密公共凭证，只需添加一次；重复添加会替换现有公共凭证。"
    },
    "opencode-go": {
      id: "opencode-go",
      name: "OpenCode Go",
      region: "Go 订阅",
      logo: "opencode-go.png",
      auth: "oauth",
      authLabel: "设备码 OAuth / API Key",
      multi: true,
      description: "OpenCode Go / Go Plus / Go Teams 订阅支持设备码 OAuth 或直接填入 API Key，支持多个账号与 5h / 周 / 月额度查询。"
    },
    "minimax-code": {
      id: "minimax-code",
      name: "MiniMax Code",
      region: "中国版 / 国际版",
      logo: "minimax.png",
      auth: "oauth",
      authLabel: "设备码 OAuth",
      multi: true,
      description: "MiniMax Code 设备码 OAuth 授权，支持中国版与国际版账号；可添加多个账号。"
    },
    "aistudio2api": {
      id: "aistudio2api",
      name: "Google AI Studio",
      region: "本机浏览器 OAuth",
      logo: "aistudio.svg",
      auth: "oauth",
      authLabel: "浏览器 OAuth",
      multi: true,
      description: "通过本机独立浏览器窗口登录 Google AI Studio，支持多个账号；-build 代码助手模型默认停用。"
    }
  };
  var PROVIDER_ORDER = ["workbuddy", "workbuddy-ai", "sensenova", "modelscope", "opencode-zen-free", "opencode-go", "minimax-code", "aistudio2api"];
  var VIEW_NAMES = { overview: 1, providers: 1, models: 1, automation: 1 };
  var PROVIDER_TABS = { credentials: 1, config: 1 };
  var AUTOMATION_TABS = { schedule: 1, accounts: 1, runs: 1 };

  var JOB_META = {
    checkin: { index: "01", name: "每日签到", short: "签到" },
    tasks: { index: "02", name: "任务中心", short: "任务中心" },
    growth: { index: "03", name: "成长中心福利", short: "成长福利" }
  };

  var state = {
    key: "",
    activeView: "overview",
    selectedProvider: "workbuddy",
    providerTab: "credentials",
    automationTab: "schedule",
    theme: "system",
    connError: "",
    signedOut: false,
    cfg: null,
    autoCfg: null,
    data: null,
    draft: null,
    dirty: false,
    credentials: [],
    modelCatalog: [],
    settingsDraft: null,
    settingsDirty: false,
    modelDraft: null,
    accountFilter: "all",
    modelFilter: "all",
    modelSearch: "",
    modelStatus: "all",
    modelCapabilities: { reasoning: false, images: false },
    modelContext: "any",
    modelDisabledReason: "any",
    modelTestFilter: "all",
    modelAdvancedOpen: false,
    modelSelected: [],
    modelTesting: false,
    modelTestStopRequested: false,
    modelTestResults: {},
    modelTestRun: null,
    modelBusy: null,
    modelBusyLoading: false,
    observability: null,
    observabilityLoading: false,
    modelUndo: null,
    runResultFilter: "all",
    busy: false,
    running: false,
    saving: false,
    settingsSaving: false,
    modelsSaving: false,
    providerSaving: false,
    accountBusy: false,
    oauthBusy: false,
    oauthFlow: null,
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
  function trim(value) { return String(value === undefined || value === null ? "" : value).trim(); }
  function lower(value) { return trim(value).toLowerCase(); }

  // ---- management key reuse ------------------------------------------------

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
    if (state.signedOut) return "";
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
    if (!key) throw new AuthError("缺少 CPA 管理密钥", 401);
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
    if (resp.status === 401 || resp.status === 403) throw new AuthError("CPA 管理接口未授权（HTTP " + resp.status + "）", resp.status);
    var text = await resp.text();
    var data = null;
    if (text) { try { data = JSON.parse(text); } catch (e) { data = null; } }
    if (!resp.ok) {
      var msg = data && typeof data === "object" ? (data.message || data.error) : "";
      throw new Error(msg || ("HTTP " + resp.status));
    }
    return data;
  }

  function patchPluginConfig(patch) {
    return mgmtFetch(CFG_PATH, { method: "PATCH", body: JSON.stringify(patch) });
  }

  // ---- UI helpers ----------------------------------------------------------

  function showBanner(kind, text, duration) {
    if (kind === "ok" && duration !== 0) {
      var old = $("banner");
      if (old) {
        if (state.bannerTimer) { clearTimeout(state.bannerTimer); state.bannerTimer = null; }
        old.hidden = true;
      }
      showToast("ok", text);
      return;
    }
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

  function showToast(kind, text) {
    var region = $("toastRegion");
    if (!region) return;
    var node = el("div", { class: "toast " + (kind || "ok"), role: "status" }, text);
    region.appendChild(node);
    setTimeout(function () {
      node.classList.add("leaving");
      setTimeout(function () {
        if (node.parentNode) node.parentNode.removeChild(node);
      }, 180);
    }, 4200);
  }

  function showActionToast(kind, text, actionLabel, onAction, duration) {
    var region = $("toastRegion");
    if (!region) return;
    var node = el("div", { class: "toast has-action " + (kind || "ok"), role: "status" });
    node.appendChild(el("span", { class: "toast-copy", text: text }));
    var action = el("button", { class: "toast-action", type: "button", text: actionLabel });
    var timer = null;
    function dismiss() {
      if (timer) clearTimeout(timer);
      if (node.parentNode) node.parentNode.removeChild(node);
    }
    action.addEventListener("click", function () {
      dismiss();
      if (onAction) onAction();
    });
    node.appendChild(action);
    region.appendChild(node);
    timer = setTimeout(function () {
      node.classList.add("leaving");
      setTimeout(function () {
        if (node.parentNode) node.parentNode.removeChild(node);
      }, 180);
    }, duration || 9000);
  }

  function confirmAction(title, message, confirmLabel) {
    var dialog = $("confirmDialog");
    if (!dialog || !dialog.showModal) return Promise.resolve(window.confirm(message));
    return new Promise(function (resolve) {
      var finished = false;
      function cleanup() {
        dialog.removeEventListener("cancel", onCancel);
        $("confirmCancel").removeEventListener("click", onDismiss);
        $("confirmAccept").removeEventListener("click", onAccept);
      }
      function done(value) {
        if (finished) return;
        finished = true;
        cleanup();
        if (dialog.open) dialog.close();
        resolve(value);
      }
      function onCancel(event) { event.preventDefault(); done(false); }
      function onDismiss() { done(false); }
      function onAccept() { done(true); }
      $("confirmTitle").textContent = title || "确认操作";
      $("confirmMessage").textContent = message || "";
      $("confirmAccept").textContent = confirmLabel || "确认";
      dialog.addEventListener("cancel", onCancel);
      $("confirmCancel").addEventListener("click", onDismiss);
      $("confirmAccept").addEventListener("click", onAccept);
      dialog.showModal();
      $("confirmCancel").focus();
    });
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

  function providerMeta(id) {
    if (id === "minimax-code-global") {
      return { id: id, name: "MiniMax Code Global", region: "国际版", logo: "minimax.png", auth: "oauth", authLabel: "设备码 OAuth", multi: true, description: "MiniMax Code 国际版设备码 OAuth 授权。" };
    }
    return PROVIDERS[id] || { id: id, name: id, region: "", logo: "logo.png", auth: "oauth", authLabel: "凭证", multi: true, description: "" };
  }

  function resourceURL(name) {
    try { return new URL(name, location.href).href; } catch (e) { return name; }
  }

  function fmtNumber(value) {
    if (value === undefined || value === null || value === "") return "—";
    var n = Number(value);
    if (!isFinite(n)) return "—";
    return n.toLocaleString("zh-CN", { maximumFractionDigits: 2 });
  }

  function fmtContext(value) {
    var n = Number(value || 0);
    if (!isFinite(n) || n <= 0) return "";
    if (n >= 1000000) return (Math.round(n / 10000) / 100) + "M ctx";
    return Math.round(n / 1000) + "K ctx";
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

  function scheduleText(job) {
    if (!job) return "未配置";
    var text = job.schedule || "";
    if (text.indexOf("every ") === 0) return "每 " + text.slice(6);
    return "每日 " + text.split(",").join(" · ");
  }

  // ---- configuration and drafts --------------------------------------------

  function providerDisabledInCfg(id) {
    var list = (state.cfg && state.cfg.disabled_providers) || [];
    return list.indexOf(id) >= 0;
  }

  function providerEnabledInCfg(id) {
    return !providerDisabledInCfg(id);
  }

  function providerExcludeKey(providerId) {
    if (providerId === "workbuddy" || providerId === "workbuddy-ai") return "workbuddy";
    if (providerId === "sensenova") return "sensenova";
    if (providerId === "modelscope") return "modelscope";
    if (providerId === "opencode-zen-free") return "opencode_zen";
    if (providerId === "opencode-go") return "opencode_go";
    if (providerId === "minimax-code") return "minimax_code";
    if (providerId === "aistudio2api" || providerId === "aistudio" || providerId === "google-aistudio") return "aistudio2api";
    return providerId;
  }

  function getExcludeList(cfg, providerId) {
    if (!cfg) return [];
    var key = providerExcludeKey(providerId);
    var list = [];
    if (key === "workbuddy") list = cfg.exclude_models || [];
    else if (key === "sensenova") list = (cfg.sensenova && cfg.sensenova.exclude_models) || [];
    else if (key === "modelscope") list = (cfg.modelscope && cfg.modelscope.exclude_models) || [];
    else if (key === "opencode_zen") list = (cfg.opencode_zen && cfg.opencode_zen.exclude_models) || [];
    else if (key === "opencode_go") list = (cfg.opencode_go && cfg.opencode_go.exclude_models) || [];
    else if (key === "minimax_code") list = (cfg.minimax_code && cfg.minimax_code.exclude_models) || [];
    else if (key === "aistudio2api") list = (cfg.aistudio2api && cfg.aistudio2api.exclude_models) || [];
    return Array.isArray(list) ? list.map(lower).filter(Boolean) : [];
  }

  function modelDisabledInCfg(providerId, modelId) {
    if (providerDisabledInCfg(providerId)) return true;
    var id = lower(modelId);
    if (!id) return false;
    var disabled = ((state.cfg && state.cfg.disabled_models) || []).map(lower);
    if (disabled.indexOf(providerId + ":" + id) >= 0) return true;
    return getExcludeList(state.cfg, providerId).indexOf(id) >= 0;
  }

  function initDraft() {
    var cfg = state.autoCfg || {};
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
    var base = state.autoCfg ? clone(state.autoCfg) : {};
    base.enabled = !!state.draft.enabled;
    base.timezone = String(state.draft.timezone || "").trim();
    base.run_on_start = !!state.draft.run_on_start;
    base.account_delay = String(state.draft.account_delay || "").trim();
    if (state.autoCfg && state.autoCfg.state_dir !== undefined) base.state_dir = state.autoCfg.state_dir;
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

  function initSettingsDraft() {
    var cfg = state.cfg || {};
    var sv = cfg.sensenova || {};
    var ms = cfg.modelscope || {};
    var oz = cfg.opencode_zen || {};
    var og = cfg.opencode_go || {};
    var mm = cfg.minimax_code || {};
    var ai = cfg.aistudio2api || {};
    state.settingsDraft = {
      provider_model_prefix: cfg.provider_model_prefix !== false,
      workbuddy: {
        site: cfg.site || "workbuddy",
        max_concurrency: cfg.max_concurrency !== undefined && cfg.max_concurrency !== null ? cfg.max_concurrency : 3,
        app_version: cfg.app_version || "5.9.3",
        cli_version: cfg.cli_version || "2.165.0"
      },
      sensenova: {
        max_concurrency: sv.max_concurrency !== undefined && sv.max_concurrency !== null ? sv.max_concurrency : 1,
        base_url: sv.base_url || "https://token.sensenova.cn/v1"
      },
      modelscope: {
        max_concurrency: ms.max_concurrency !== undefined && ms.max_concurrency !== null ? ms.max_concurrency : 1,
        base_url: ms.base_url || "https://api-inference.modelscope.cn/v1"
      },
      opencode_zen: {
        max_concurrency: oz.max_concurrency !== undefined && oz.max_concurrency !== null ? oz.max_concurrency : 2,
        opencode_version: oz.opencode_version || "2.2.5"
      },
      opencode_go: {
        max_concurrency: og.max_concurrency !== undefined && og.max_concurrency !== null ? og.max_concurrency : 2,
        session_id: og.session_id || "cpa-main",
        user_agent: og.user_agent || "opencode/1.2.0",
        base_url: og.base_url || "https://opencode.ai/inference/go",
        console_url: og.console_url || "https://opencode.ai/console",
        plan: og.plan || "auto"
      },
      minimax_code: {
        max_concurrency: mm.max_concurrency !== undefined && mm.max_concurrency !== null ? mm.max_concurrency : 2,
        region: mm.region === "global" ? "global" : "cn",
        base_url: mm.base_url || ""
      },
      aistudio2api: {
        data_dir: ai.data_dir || "",
        proxy: ai.proxy || "",
        per_account_concurrency: ai.per_account_concurrency !== undefined && ai.per_account_concurrency !== null ? ai.per_account_concurrency : 2,
        max_active_workers: ai.max_active_workers !== undefined && ai.max_active_workers !== null ? ai.max_active_workers : 5,
        enable_assistant_models: !!ai.enable_assistant_models
      }
    };
    state.settingsDirty = false;
  }

  function initModelDraft() {
    var cfg = state.cfg || {};
    state.modelDraft = {
      disabledModels: ((cfg.disabled_models || []).map(lower).filter(Boolean)),
      exclude: {
        workbuddy: getExcludeList(cfg, "workbuddy"),
        sensenova: getExcludeList(cfg, "sensenova"),
        modelscope: getExcludeList(cfg, "modelscope"),
        opencode_zen: getExcludeList(cfg, "opencode-zen-free"),
        opencode_go: getExcludeList(cfg, "opencode-go"),
        minimax_code: getExcludeList(cfg, "minimax-code"),
        aistudio2api: getExcludeList(cfg, "aistudio2api")
      }
    };
  }

  function hasDirtyState() {
    return state.dirty || state.settingsDirty;
  }

  // ---- data loading --------------------------------------------------------

  function credentialService(entry) {
    if (!entry || typeof entry !== "object") return "";
    var provider = lower(entry.provider || entry.type || "");
    if (provider === "workbuddy") {
      var site = lower(entry.oauth_provider || entry.site || "workbuddy");
      if (site === "workbuddyai") site = "workbuddy-ai";
      return site === "workbuddy-ai" ? "workbuddy-ai" : "workbuddy";
    }
    if (provider === "workbuddy-ai" || provider === "workbuddyai") return "workbuddy-ai";
    if (provider === "sensenova") return "sensenova";
    if (provider === "modelscope") return "modelscope";
    if (provider === "opencode-zen-free") return "opencode-zen-free";
    if (provider === "opencode-go" || provider === "opencode-go-oauth") return "opencode-go";
    if (provider === "minimax-code" || provider === "minimax-code-global" || provider === "minimax" || provider === "mcode") return "minimax-code";
    if (provider === "aistudio2api" || provider === "aistudio" || provider === "google-aistudio") return "aistudio2api";
    return "";
  }

  function normalizeCredentials(doc) {
    var files = doc && (doc.files || doc.credentials || doc.data);
    if (!Array.isArray(files)) return [];
    var out = [];
    files.forEach(function (entry) {
      if (!entry || typeof entry !== "object") return;
      var service = credentialService(entry);
      if (!service) return;
      var copy = clone(entry);
      copy.service = service;
      out.push(copy);
    });
    out.sort(function (a, b) {
      var ai = PROVIDER_ORDER.indexOf(a.service);
      var bi = PROVIDER_ORDER.indexOf(b.service);
      if (ai !== bi) return ai - bi;
      return String(a.label || a.name || a.id || "").localeCompare(String(b.label || b.name || b.id || ""), "zh-CN");
    });
    return out;
  }

  async function loadAll(options) {
    var opts = options || {};
    var silent = !!opts.silent;
    if (silent && hasDirtyState()) return false;
    if (!activeKey()) {
      if (!silent) showGate();
      return false;
    }
    if (!silent) setBusy(true);
    var seq = ++state.requestSeq;
    try {
      var credentialsDoc = await mgmtFetch(CREDENTIALS_PATH);
      if (seq !== state.requestSeq) return false;
      var cfgDoc = await mgmtFetch(CFG_PATH);
      if (seq !== state.requestSeq) return false;
      var autoStatus = await mgmtFetch(MGMT);
      if (seq !== state.requestSeq) return false;
      var modelsDoc = await mgmtFetch(MODELS_PATH);
      if (seq !== state.requestSeq) return false;
      var observabilityDoc = null;
      try { observabilityDoc = await mgmtFetch(OBSERVABILITY_PATH); } catch (obsErr) { if (obsErr instanceof AuthError) throw obsErr; }
      if (seq !== state.requestSeq) return false;

      state.credentials = normalizeCredentials(credentialsDoc);
      state.cfg = cfgDoc && typeof cfgDoc === "object" ? cfgDoc : {};
      state.autoCfg = state.cfg.automation && typeof state.cfg.automation === "object" ? state.cfg.automation : null;
      state.data = autoStatus || null;
      state.modelCatalog = (modelsDoc && Array.isArray(modelsDoc.providers)) ? modelsDoc.providers : [];
      state.observability = observabilityDoc || null;

      if (!state.dirty) initDraft();
      if (!state.settingsDirty) initSettingsDraft();
      initModelDraft();
      state.lastUpdated = new Date();
      state.connError = "";
      state.signedOut = false;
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

  async function refreshCredentialsOnly() {
    if (!activeKey()) { showGate(); return false; }
    state.accountBusy = true;
    setBusy(true);
    try {
      var doc = await mgmtFetch(CREDENTIALS_PATH);
      state.credentials = normalizeCredentials(doc);
      renderAll();
      return true;
    } catch (err) {
      setBannerError(err);
      return false;
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  function showGate(message) {
    var gate = $("keyGate");
    var app = $("appContent");
    if (gate) gate.hidden = false;
    if (app) app.hidden = true;
    var pill = $("masterPill");
    if (pill) {
      var card = pill.closest ? pill.closest(".connection-card") : null;
      if (card) card.className = "connection-card";
      pill.textContent = "需要管理密钥";
    }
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
    state.connError = message || "管理接口未授权";
    state.signedOut = true;
    state.key = "";
    state.data = null;
    state.credentials = [];
    state.modelCatalog = [];
    state.dirty = false;
    state.settingsDirty = false;
    state.draft = null;
    state.settingsDraft = null;
    state.modelDraft = null;
    state.modelSelected = [];
    state.modelTestResults = {};
    state.modelTestRun = null;
    state.modelUndo = null;
    state.modelTesting = false;
    state.modelTestStopRequested = false;
    cancelOAuthFlow(true);
    forgetSessionKey();
    showGate((message || "CPA 管理接口未授权") + "。请在管理面板勾选“记住密码”后重新打开本页，或在下方输入有效管理密钥。");
  }

  // ---- themes and routing --------------------------------------------------

  var PAGE_TITLES = {
    overview: "概览",
    providers: "供应商",
    models: "模型",
    automation: "自动化"
  };

  function prefersDark() {
    return !!(window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  }

  function applyTheme(choice, persist) {
    if (choice !== "light" && choice !== "dark") choice = "system";
    state.theme = choice;
    var resolved = choice === "system" ? (prefersDark() ? "dark" : "light") : choice;
    document.documentElement.setAttribute("data-theme", resolved);
    var select = $("themeSelect");
    if (select) select.value = choice;
    if (persist) {
      try { localStorage.setItem(THEME_STORE, choice); } catch (e) { /* ignore */ }
    }
  }

  function initTheme() {
    var saved = "system";
    try { saved = localStorage.getItem(THEME_STORE) || "system"; } catch (e) { /* ignore */ }
    applyTheme(saved, false);
    if (window.matchMedia) {
      var media = window.matchMedia("(prefers-color-scheme: dark)");
      var onChange = function () { if (state.theme === "system") applyTheme("system", false); };
      if (media.addEventListener) media.addEventListener("change", onChange);
      else if (media.addListener) media.addListener(onChange);
    }
    var select = $("themeSelect");
    if (select) select.addEventListener("change", function () { applyTheme(select.value, true); });
  }

  function validProvider(id) {
    return PROVIDER_ORDER.indexOf(id) >= 0;
  }

  function parseModelRouteQuery(query) {
    var params = {};
    try {
      new URLSearchParams(query || "").forEach(function (value, key) { params[key] = value; });
    } catch (e) { /* ignore malformed query */ }
    var status = params.status === "enabled" || params.status === "disabled" ? params.status : "all";
    var context = params.ctx === "32k" || params.ctx === "128k" || params.ctx === "256k" || params.ctx === "unknown" ? params.ctx : "any";
    var reason = params.reason === "manual" || params.reason === "exclude" || params.reason === "both" ? params.reason : "any";
    var testFilter = params.test === "passed" || params.test === "unavailable" || params.test === "failed" || params.test === "untested" ? params.test : "all";
    var caps = String(params.caps || "").split(",").map(function (value) { return lower(value.trim()); });
    return {
      status: status,
      capabilities: { reasoning: caps.indexOf("reasoning") >= 0, images: caps.indexOf("image") >= 0 || caps.indexOf("images") >= 0 },
      context: context,
      disabledReason: reason,
      testFilter: testFilter,
      search: String(params.q || "")
    };
  }

  function modelRouteQuery(route) {
    var parts = [];
    if (route.status && route.status !== "all") parts.push("status=" + encodeURIComponent(route.status));
    var caps = [];
    if (route.capabilities && route.capabilities.reasoning) caps.push("reasoning");
    if (route.capabilities && route.capabilities.images) caps.push("image");
    if (caps.length) parts.push("caps=" + encodeURIComponent(caps.join(",")));
    if (route.context && route.context !== "any") parts.push("ctx=" + encodeURIComponent(route.context));
    if (route.disabledReason && route.disabledReason !== "any") parts.push("reason=" + encodeURIComponent(route.disabledReason));
    if (route.testFilter && route.testFilter !== "all") parts.push("test=" + encodeURIComponent(route.testFilter));
    var search = String(route.search || "").trim();
    if (search) parts.push("q=" + encodeURIComponent(search));
    return parts.join("&");
  }

  function parseHash(raw) {
    var text = String(raw || "").replace(/^#/, "").replace(/^\/+/, "");
    var query = "";
    var queryAt = text.indexOf("?");
    if (queryAt >= 0) {
      query = text.slice(queryAt + 1);
      text = text.slice(0, queryAt);
    }
    var parts = text.split("/").filter(Boolean).map(function (part) {
      try { return decodeURIComponent(part); } catch (e) { return part; }
    });
    var view = parts[0] || "overview";
    if (view === "accounts") return { view: "providers", provider: "workbuddy", providerTab: "credentials" };
    if (view === "settings") return { view: "providers", provider: "workbuddy", providerTab: "config" };
    if (!VIEW_NAMES[view]) return { view: "overview" };
    if (view === "providers") {
      var provider = validProvider(parts[1]) ? parts[1] : "workbuddy";
      var providerTab = PROVIDER_TABS[parts[2]] ? parts[2] : "credentials";
      return { view: view, provider: provider, providerTab: providerTab };
    }
    if (view === "models") {
      var filters = parseModelRouteQuery(query);
      filters.view = view;
      filters.provider = validProvider(parts[1]) ? parts[1] : "all";
      return filters;
    }
    if (view === "automation") {
      return { view: view, automationTab: AUTOMATION_TABS[parts[1]] ? parts[1] : "schedule" };
    }
    return { view: view };
  }

  function modelRouteFromState() {
    return {
      view: "models",
      provider: state.modelFilter,
      status: state.modelStatus,
      capabilities: { reasoning: !!state.modelCapabilities.reasoning, images: !!state.modelCapabilities.images },
      context: state.modelContext,
      disabledReason: state.modelDisabledReason,
      testFilter: state.modelTestFilter,
      search: state.modelSearch
    };
  }

  function routeFromState() {
    if (state.activeView === "providers") {
      return { view: "providers", provider: state.selectedProvider, providerTab: state.providerTab };
    }
    if (state.activeView === "models") {
      return modelRouteFromState();
    }
    if (state.activeView === "automation") {
      return { view: "automation", automationTab: state.automationTab };
    }
    return { view: "overview" };
  }

  function hashForRoute(route) {
    if (route.view === "providers") {
      return "#/providers/" + route.provider + "/" + (route.providerTab || "credentials");
    }
    if (route.view === "models") {
      var base = route.provider && route.provider !== "all" ? "#/models/" + route.provider : "#/models";
      var query = modelRouteQuery(route);
      return query ? base + "?" + query : base;
    }
    if (route.view === "automation") {
      return "#/automation/" + (route.automationTab || "schedule");
    }
    return "#/overview";
  }

  function syncRouteUI() {
    var buttons = document.querySelectorAll("[data-view-link]");
    for (var i = 0; i < buttons.length; i++) {
      var active = buttons[i].dataset.viewLink === state.activeView;
      buttons[i].classList.toggle("active", active);
      if (active) buttons[i].setAttribute("aria-current", "page");
      else buttons[i].removeAttribute("aria-current");
    }
    var views = document.querySelectorAll(".view[data-view]");
    for (var j = 0; j < views.length; j++) views[j].hidden = views[j].dataset.view !== state.activeView;
    var title = $("pageTitle");
    if (title) title.textContent = PAGE_TITLES[state.activeView] || "概览";

    var providerTabs = document.querySelectorAll("#providerTabs [data-provider-tab]");
    for (var p = 0; p < providerTabs.length; p++) {
      var pActive = providerTabs[p].dataset.providerTab === state.providerTab;
      providerTabs[p].classList.toggle("active", pActive);
      providerTabs[p].setAttribute("aria-selected", pActive ? "true" : "false");
    }
    var credentials = $("providerPaneCredentials");
    var config = $("providerPaneConfig");
    if (credentials) credentials.hidden = state.providerTab !== "credentials";
    if (config) config.hidden = state.providerTab !== "config";

    var autoTabs = document.querySelectorAll("#automationTabs [data-automation-tab]");
    for (var a = 0; a < autoTabs.length; a++) {
      var aActive = autoTabs[a].dataset.automationTab === state.automationTab;
      autoTabs[a].classList.toggle("active", aActive);
      autoTabs[a].setAttribute("aria-selected", aActive ? "true" : "false");
    }
    var panes = document.querySelectorAll("[data-automation-panel]");
    for (var q = 0; q < panes.length; q++) panes[q].hidden = panes[q].dataset.automationPanel !== state.automationTab;
  }

  function applyRoute(route) {
    var next = route || { view: "overview" };
    var previousProvider = state.selectedProvider;
    var before = [state.activeView, state.selectedProvider, state.providerTab, state.modelFilter, state.modelStatus, state.modelCapabilities.reasoning, state.modelCapabilities.images, state.modelContext, state.modelDisabledReason, state.modelTestFilter, state.modelSearch, state.automationTab].join("|");
    state.activeView = VIEW_NAMES[next.view] ? next.view : "overview";
    if (state.activeView === "providers") {
      state.selectedProvider = validProvider(next.provider) ? next.provider : "workbuddy";
      state.providerTab = PROVIDER_TABS[next.providerTab] ? next.providerTab : "credentials";
    } else if (state.activeView === "models") {
      state.modelFilter = validProvider(next.provider) ? next.provider : "all";
      state.modelStatus = next.status === "enabled" || next.status === "disabled" ? next.status : "all";
      state.modelCapabilities = {
        reasoning: !!(next.capabilities && next.capabilities.reasoning),
        images: !!(next.capabilities && next.capabilities.images)
      };
      state.modelContext = next.context === "32k" || next.context === "128k" || next.context === "256k" || next.context === "unknown" ? next.context : "any";
      state.modelDisabledReason = next.disabledReason === "manual" || next.disabledReason === "exclude" || next.disabledReason === "both" ? next.disabledReason : "any";
      state.modelTestFilter = next.testFilter === "passed" || next.testFilter === "unavailable" || next.testFilter === "failed" || next.testFilter === "untested" ? next.testFilter : "all";
      state.modelSearch = String(next.search || "");
    } else if (state.activeView === "automation") {
      state.automationTab = AUTOMATION_TABS[next.automationTab] ? next.automationTab : "schedule";
    }
    if (previousProvider !== state.selectedProvider) resetCredentialForms();
    syncRouteUI();
    renderAll();
    var after = [state.activeView, state.selectedProvider, state.providerTab, state.modelFilter, state.modelStatus, state.modelCapabilities.reasoning, state.modelCapabilities.images, state.modelContext, state.modelDisabledReason, state.modelTestFilter, state.modelSearch, state.automationTab].join("|");
    if (before !== after && state.cfg) window.scrollTo(0, 0);
  }

  function navigateRoute(route, replace) {
    var hash = hashForRoute(route);
    if (location.hash === hash) {
      applyRoute(parseHash(hash));
      return;
    }
    if (replace) {
      try { history.replaceState(null, "", hash); } catch (e) { location.hash = hash; return; }
      applyRoute(parseHash(hash));
      return;
    }
    location.hash = hash;
  }

  function syncModelRoute() {
    try { history.replaceState(null, "", hashForRoute(routeFromState())); } catch (e) { /* ignore */ }
  }

  function navigateView(view) {
    if (view === "providers") navigateRoute({ view: "providers", provider: state.selectedProvider, providerTab: state.providerTab });
    else if (view === "models") navigateRoute(modelRouteFromState());
    else if (view === "automation") navigateRoute({ view: "automation", automationTab: state.automationTab });
    else navigateRoute({ view: "overview" });
  }

  function openProvider(providerId, tab) {
    navigateRoute({ view: "providers", provider: validProvider(providerId) ? providerId : "workbuddy", providerTab: tab || "credentials" });
  }

  function selectTab(name) {
    if (name === "accounts") openProvider(state.selectedProvider, "credentials");
    else if (name === "settings") openProvider(state.selectedProvider, "config");
    else navigateView(name);
  }

  function resetCredentialForms() {
    ["senseNovaKeyPanel", "modelScopeTokenPanel", "openCodeGoKeyPanel"].forEach(function (id) {
      var panel = $(id);
      if (panel) panel.hidden = true;
    });
    ["senseKey", "modelScopeToken", "openCodeGoKey"].forEach(function (id) {
      var input = $(id);
      if (input) input.value = "";
    });
    ["btnShowSenseForm", "btnShowModelScopeForm", "btnShowOpenCodeGoKeyForm"].forEach(function (id) {
      var btn = $(id);
      if (btn) btn.setAttribute("aria-expanded", "false");
    });
  }

  function renderTopPill() {
    var pill = $("masterPill");
    if (!pill) return;
    var card = pill.closest ? pill.closest(".connection-card") : null;
    if (state.connError) {
      if (card) card.className = "connection-card off";
      pill.textContent = "未连接";
      return;
    }
    if (!state.cfg) {
      if (card) card.className = "connection-card";
      pill.textContent = "正在读取";
      return;
    }
    var enabledProviders = 0;
    PROVIDER_ORDER.forEach(function (id) { if (providerEnabledInCfg(id)) enabledProviders++; });
    if (card) card.className = "connection-card " + (enabledProviders > 0 ? "live" : "off");
    pill.textContent = "已连接 · " + enabledProviders + " 个供应商启用";
  }

  function renderTabCounts() {
    var providerCount = $("navProviderCount");
    if (providerCount) {
      var enabledProviders = 0;
      PROVIDER_ORDER.forEach(function (id) { if (providerEnabledInCfg(id)) enabledProviders++; });
      providerCount.textContent = state.cfg ? enabledProviders + "/" + PROVIDER_ORDER.length : "";
    }
    var modelCount = $("navModelCount");
    if (modelCount) {
      var total = 0;
      var enabled = 0;
      state.modelCatalog.forEach(function (provider) {
        (provider.models || []).forEach(function (model) {
          total++;
          if (!modelDisabledInCfg(provider.id, model.id)) enabled++;
        });
      });
      modelCount.textContent = total ? (enabled + "/" + total) : "";
    }
  }

  function earliestAutomationNextRun(timezone) {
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

  function renderOverviewStats() {
    var root = $("overviewStats");
    clear(root);
    if (!state.cfg) return;
    var tz = (state.data && state.data.timezone) || "Asia/Shanghai";
    var enabledProviders = 0;
    PROVIDER_ORDER.forEach(function (id) { if (providerEnabledInCfg(id)) enabledProviders++; });
    var disabledAccounts = state.credentials.filter(function (a) { return !!a.disabled; }).length;
    var invalidAccounts = state.credentials.filter(function (a) {
      return !a.disabled && (a.unavailable || a.requires_sign_in || String(a.status || "").toLowerCase() === "error");
    }).length;
    var validAccounts = Math.max(0, state.credentials.length - disabledAccounts - invalidAccounts);
    var totalModels = 0;
    var enabledModels = 0;
    state.modelCatalog.forEach(function (provider) {
      (provider.models || []).forEach(function (model) {
        totalModels++;
        if (!modelDisabledInCfg(provider.id, model.id)) enabledModels++;
      });
    });
    var autoText = "未启用";
    var autoSub = "WorkBuddy 云端自动化默认关闭";
    if (state.data) {
      autoText = state.data.enabled ? (state.data.loop_running ? "运行中" : "已开启") : "已关闭";
      autoSub = state.data.enabled ? ("下次 " + earliestAutomationNextRun(tz)) : "可在自动化页开启";
    }
    var items = [
      { label: "已启用供应商", value: enabledProviders + " / " + PROVIDER_ORDER.length, mono: false, sub: "停用后保留凭证与配置" },
      { label: "有效凭证", value: String(validAccounts), mono: true, sub: state.credentials.length ? ("共 " + state.credentials.length + " 个" + (disabledAccounts + invalidAccounts ? " · " + (disabledAccounts + invalidAccounts) + " 个需处理" : " · 全部可用")) : "尚未添加凭证" },
      { label: "可用模型", value: enabledModels + " / " + totalModels, mono: true, sub: totalModels ? "已启用 / 已知模型" : "正在读取模型目录" },
      { label: "自动化", value: autoText, mono: false, sub: autoSub }
    ];
    items.forEach(function (item) {
      root.appendChild(el("article", { class: "stat" },
        el("div", { class: "stat-label", text: item.label }),
        el("div", { class: "stat-value " + (item.mono ? "mono" : ""), text: item.value }),
        el("div", { class: "stat-sub", text: item.sub })
      ));
    });
  }

  function providerCatalog(id) {
    for (var i = 0; i < state.modelCatalog.length; i++) {
      if (state.modelCatalog[i].id === id) return state.modelCatalog[i];
    }
    return { id: id, name: providerMeta(id).name, enabled: providerEnabledInCfg(id), models: [] };
  }

  function renderProviderCards() {
    var root = $("providerGrid");
    clear(root);
    if (!state.cfg) return;
    PROVIDER_ORDER.forEach(function (id) {
      var meta = providerMeta(id);
      var enabled = providerEnabledInCfg(id);
      var accounts = state.credentials.filter(function (entry) { return entry.service === id; });
      var catalog = providerCatalog(id);
      var models = catalog.models || [];
      var enabledModels = models.filter(function (model) { return !modelDisabledInCfg(id, model.id); }).length;
      var accountAction = el("button", {
        class: "btn btn-ghost btn-sm", type: "button",
        onclick: function () { openProvider(id, "credentials"); }
      }, el("span", { text: "管理账号" }));
      var modelAction = el("button", {
        class: "btn btn-ghost btn-sm", type: "button",
        onclick: function () { navigateRoute({ view: "models", provider: id }); }
      }, el("span", { text: "管理模型" }));
      var actions = [accountAction, modelAction];
      if (id === "workbuddy") {
        actions.push(el("button", {
          class: "btn btn-ghost btn-sm", type: "button",
          onclick: function () { navigateView("automation"); }
        }, el("span", { text: "自动化" })));
      }
      var switchControl = makeSwitch(enabled, "启用或停用 " + meta.name, function (checked) {
        toggleProvider(id, checked);
      });
      var card = el("article", { class: "provider-card" + (enabled ? "" : " disabled") },
        el("div", { class: "provider-card-head" },
          el("img", { class: "provider-logo", src: resourceURL(meta.logo), alt: "" }),
          el("div", { class: "provider-switch-line" }, switchControl, el("span", { text: enabled ? "已启用" : "已停用" }))
        ),
        el("div", {},
          el("div", { class: "provider-name", text: meta.name }),
          el("div", { class: "provider-region", text: meta.region })
        ),
        el("p", { class: "provider-desc", text: meta.description }),
        el("div", { class: "provider-meta" },
          el("span", { class: "badge badge-none", text: meta.authLabel }),
          el("span", { class: "badge badge-none", text: meta.multi ? "多账号" : "单凭证" }),
          el("span", { class: "badge badge-none", text: accounts.length + " 个账号" }),
          el("span", { class: "badge badge-none", text: enabledModels + "/" + models.length + " 个模型" })
        ),
        el("div", { class: "provider-actions" }, actions)
      );
      root.appendChild(card);
    });
  }

  function renderOverviewAutomation() {
    var root = $("overviewAutomation");
    clear(root);
    if (!state.data) {
      root.appendChild(el("div", { class: "empty", text: "正在读取 WorkBuddy 自动化状态…" }));
      return;
    }
    var tz = state.data.timezone || "Asia/Shanghai";
    var accounts = (state.data.accounts || []).filter(function (a) { return a.provider === "workbuddy"; });
    var runs = state.data.last_runs || [];
    var latest = runs.length ? (runs[0].summary || runs[0].error || statusMeta(runs[0].status).label) : "尚无执行记录";
    var items = [
      { label: "调度状态", value: state.data.enabled ? (state.data.loop_running ? "调度运行中" : "已开启") : "自动调度已关闭", mono: false, sub: "WorkBuddy 签到 / 任务中心 / 成长福利" },
      { label: "下次运行", value: state.data.enabled ? earliestAutomationNextRun(tz) : "—", mono: true, sub: "时区 " + tz },
      { label: "最近结果", value: latest, mono: false, sub: accounts.length ? ("托管 " + accounts.length + " 个 WorkBuddy 账号") : "尚未检测到 WorkBuddy 凭证" }
    ];
    items.forEach(function (item) {
      root.appendChild(el("div", { class: "mini-stat" },
        el("div", { class: "label", text: item.label }),
        el("div", { class: "value " + (item.mono ? "mono" : ""), text: item.value }),
        el("div", { class: "sub", text: item.sub })
      ));
    });
  }

  function renderOverviewAttention() {
    var root = $("overviewAttention");
    if (!root) return;
    clear(root);
    var items = [];
    state.credentials.forEach(function (entry) {
      if (entry.disabled) return;
      var message = "";
      if (entry.requires_sign_in) message = "需要重新登录";
      else if (entry.unavailable) message = "当前不可用";
      else if (String(entry.status || "").toLowerCase() === "error") message = "凭证状态异常";
      if (!message) return;
      var label = entry.label || entry.name || entry.id || providerMeta(entry.service).name;
      items.push({
        severity: "err",
        text: label + " · " + message,
        action: "查看凭证",
        run: function () { openProvider(entry.service, "credentials"); }
      });
    });
    if (state.data && state.data.enabled && !state.data.loop_running) {
      items.push({
        severity: "warn",
        text: "自动调度已开启，但后台循环尚未运行",
        action: "查看调度",
        run: function () { navigateRoute({ view: "automation", automationTab: "schedule" }); }
      });
    }
    var runs = (state.data && state.data.last_runs) || [];
    if (runs.length && (runs[0].status === "failed" || runs[0].status === "partial")) {
      items.push({
        severity: "warn",
        text: "最近一次自动化执行未完全成功",
        action: "查看记录",
        run: function () { navigateRoute({ view: "automation", automationTab: "runs" }); }
      });
    }
    if (state.observability && state.observability.health && state.observability.health.degraded) {
      items.push({
        severity: "warn",
        text: "近 5 分钟 WorkBuddy 上游疑似劣化：慢响应或 5xx 占比升高",
        action: "查看观测",
        run: function () {
          var panel = $("overviewObservabilityPanel");
          if (panel && panel.scrollIntoView) panel.scrollIntoView({ behavior: "smooth" });
        }
      });
    }
    if (state.observability && state.observability.restrictions && (state.observability.restrictions.site_holds || []).length) {
      items.push({
        severity: "warn",
        text: "11140 风控连坐保护暂停中（插件本地保护，非 CPA 封号）",
        action: "解除暂停",
        run: function () { releaseRestrictionHolds(); }
      });
    }
    if (!items.length) {
      root.hidden = true;
      return;
    }
    root.hidden = false;
    root.appendChild(el("h2", { text: "需要关注" }));
    var list = el("div", { class: "attention-list" });
    items.slice(0, 8).forEach(function (item) {
      list.appendChild(el("div", { class: "attention-item" },
        el("span", {}, el("strong", { class: "badge " + (item.severity === "err" ? "badge-failed" : "badge-partial"), text: item.severity === "err" ? "异常" : "提醒" }), item.text),
        el("button", { class: "btn btn-secondary btn-sm", type: "button", onclick: item.run }, item.action)
      ));
    });
    root.appendChild(list);
  }

  function renderProviderNav() {
    var root = $("providerNav");
    if (!root || !state.cfg) return;
    clear(root);
    PROVIDER_ORDER.forEach(function (id) {
      var meta = providerMeta(id);
      var enabled = providerEnabledInCfg(id);
      var accounts = state.credentials.filter(function (entry) { return entry.service === id; }).length;
      var active = state.selectedProvider === id;
      root.appendChild(el("button", {
        class: "provider-nav-item" + (active ? " active" : "") + (enabled ? " enabled" : ""),
        type: "button",
        "aria-current": active ? "true" : null,
        onclick: function () { openProvider(id, state.providerTab); }
      },
        el("img", { src: resourceURL(meta.logo), alt: "" }),
        el("span", { class: "provider-nav-copy" },
          el("span", { class: "provider-nav-name", text: meta.name }),
          el("span", { class: "provider-nav-meta", text: meta.region + " · " + accounts + " 凭证" })
        ),
        el("span", { class: "provider-nav-state", "aria-label": enabled ? "已启用" : "已停用" })
      ));
    });
  }

  function renderProviderDetail() {
    var root = $("providerDetailHeader");
    if (!root || !state.cfg) return;
    var id = validProvider(state.selectedProvider) ? state.selectedProvider : "workbuddy";
    var meta = providerMeta(id);
    var enabled = providerEnabledInCfg(id);
    var accounts = state.credentials.filter(function (entry) { return entry.service === id; }).length;
    var models = providerCatalog(id).models || [];
    var enabledModels = models.filter(function (model) { return !modelDisabledInCfg(id, model.id); }).length;

    ["btnAddWorkbuddy", "btnAddWorkbuddyAI", "btnAddMiniMax", "btnAddMiniMaxGlobal", "btnAddAIStudio", "btnAddOpenCodeGo", "btnShowOpenCodeGoKeyForm", "btnShowSenseForm", "btnShowModelScopeForm"].forEach(function (buttonId) {
      var btn = $(buttonId);
      if (btn) btn.hidden = true;
    });
    if (id === "workbuddy" && $("btnAddWorkbuddy")) $("btnAddWorkbuddy").hidden = false;
    if (id === "workbuddy-ai" && $("btnAddWorkbuddyAI")) $("btnAddWorkbuddyAI").hidden = false;
    if (id === "minimax-code") {
      if ($("btnAddMiniMax")) $("btnAddMiniMax").hidden = false;
      if ($("btnAddMiniMaxGlobal")) $("btnAddMiniMaxGlobal").hidden = false;
    }
    if (id === "aistudio2api" && $("btnAddAIStudio")) $("btnAddAIStudio").hidden = false;
    if (id === "opencode-go" && $("btnAddOpenCodeGo")) $("btnAddOpenCodeGo").hidden = false;
    if (id === "opencode-go" && $("btnShowOpenCodeGoKeyForm")) $("btnShowOpenCodeGoKeyForm").hidden = false;
    if (id === "sensenova" && $("btnShowSenseForm")) $("btnShowSenseForm").hidden = false;
    if (id === "modelscope" && $("btnShowModelScopeForm")) $("btnShowModelScopeForm").hidden = false;
    var oauthBox = $("oauthFlow");
    if (oauthBox && state.oauthFlow) {
      var oauthProvider = state.oauthFlow.provider === "minimax-code-global" ? "minimax-code" : state.oauthFlow.provider;
      oauthBox.hidden = oauthProvider !== id;
    }

    clear(root);
    var switchControl = makeSwitch(enabled, "启用或停用 " + meta.name, function (checked) {
      toggleProvider(id, checked);
    });
    root.appendChild(el("div", { class: "provider-header-main" },
      el("img", { class: "provider-header-logo", src: resourceURL(meta.logo), alt: "" }),
      el("div", { class: "provider-header-copy" },
        el("div", { class: "provider-header-title" },
          el("h2", { text: meta.name }),
          el("span", { class: "badge badge-none", text: meta.region }),
          el("span", { class: "badge " + (enabled ? "badge-ok" : "badge-none"), text: enabled ? "已启用" : "已停用" })
        ),
        el("p", { class: "provider-header-desc", text: meta.description })
      )
    ));
    root.appendChild(el("div", { class: "provider-header-actions" },
      el("span", { class: "badge badge-none", text: meta.authLabel }),
      el("div", { class: "provider-switch-line" }, switchControl, el("span", { text: enabled ? "启用" : "停用" })),
      el("div", { class: "provider-header-stat" }, el("strong", { text: String(accounts) }), el("span", { text: "凭证" })),
      el("div", { class: "provider-header-stat" }, el("strong", { text: enabledModels + "/" + models.length }), el("span", { text: "模型启用" }))
    ));
    var title = $("providerCredentialTitle");
    if (title) title.textContent = meta.name + " 凭证";
  }

  function busyLevelMeta(level) {
    switch (lower(level)) {
      case "idle": return { text: "空闲", cls: "badge-ok" };
      case "normal": return { text: "正常", cls: "badge-none" };
      case "busy": return { text: "繁忙", cls: "badge-partial" };
      case "congested": return { text: "拥堵", cls: "badge-partial" };
      case "unavailable": return { text: "不可用", cls: "badge-failed" };
      case "unknown": return { text: "繁忙度未知", cls: "badge-none" };
      default: return null;
    }
  }

  function pctText(ratio) {
    return Math.round((Number(ratio) || 0) * 100) + "%";
  }

  async function refreshObservability(silent) {
    if (state.observabilityLoading) return false;
    state.observabilityLoading = true;
    try {
      state.observability = await mgmtFetch(OBSERVABILITY_PATH);
      renderOverview();
      return true;
    } catch (err) {
      if (err instanceof AuthError) { handleAuthLost(err.message); return false; }
      if (!silent) showBanner("err", "观测数据读取失败：" + (err.message || "未知错误"));
      return false;
    } finally {
      state.observabilityLoading = false;
    }
  }

  async function releaseRestrictionHolds() {
    if (state.observabilityLoading) return;
    state.observabilityLoading = true;
    try {
      state.observability = await mgmtFetch(OBSERVABILITY_RELEASE_PATH, { method: "POST", body: "{}" });
      showToast("ok", "已解除插件本地的风控暂停与账号限制冷却");
      renderOverview();
    } catch (err) {
      if (err instanceof AuthError) { handleAuthLost(err.message); return; }
      showBanner("err", "解除暂停失败：" + (err.message || "未知错误"));
    } finally {
      state.observabilityLoading = false;
      renderOverviewObservability();
    }
  }

  async function queryModelBusy(force) {
    if (state.modelBusyLoading) return;
    state.modelBusyLoading = true;
    renderModels();
    try {
      state.modelBusy = await mgmtFetch(MODELS_BUSY_PATH, { method: "POST", body: JSON.stringify({ fresh: !!force }) });
      if (state.modelBusy && state.modelBusy.unsupported) showBanner("warn", "上游 /v2/chat/busy 未开放（404），本进程后续不再重复探测");
    } catch (err) {
      if (err instanceof AuthError) { handleAuthLost(err.message); return; }
      showBanner("err", "繁忙度查询失败：" + (err.message || "未知错误"));
    } finally {
      state.modelBusyLoading = false;
      renderModels();
    }
  }

  function obsSectionTitle(text) {
    return el("div", { class: "model-group-title" }, el("strong", { text: text }));
  }

  function renderOverviewObservability() {
    var root = $("overviewObservability");
    if (!root) return;
    clear(root);
    var doc = state.observability;
    if (!doc || typeof doc !== "object") {
      root.appendChild(el("div", { class: "empty", text: "暂无观测数据（点击“刷新观测”重试）。" }));
      return;
    }
    var health = doc.health || {};
    var summaryLine = el("div", { class: "model-badges" },
      el("span", { class: "badge " + (health.degraded ? "badge-partial" : "badge-ok"), text: health.degraded ? "上游疑似劣化" : (health.samples < (health.min_samples || 10) ? "样本积累中" : "上游延迟正常") }),
      el("span", { class: "badge badge-none", text: "近 " + (health.window_seconds || 300) + "s 样本 " + (health.samples || 0) }),
      el("span", { class: "badge badge-none", text: "慢 TTFB(≥8s) " + pctText(health.slow_ratio) + "（" + (health.slow || 0) + "）" }),
      el("span", { class: "badge badge-none", text: "5xx " + pctText(health.fail_ratio) + "（" + (health.fails_5xx || 0) + "）" })
    );
    root.appendChild(summaryLine);

    var restrictions = doc.restrictions || {};
    var holds = restrictions.site_holds || [];
    if (holds.length || restrictions.account_cooldowns) {
      var holdNames = holds.map(function (h) { return h.site + " 剩余 " + h.remaining_seconds + "s"; }).join("，");
      root.appendChild(el("div", { class: "attention-list" },
        el("div", { class: "attention-item" },
          el("span", {}, el("strong", { class: "badge badge-partial", text: "风控保护" }),
            (holdNames ? "站点暂停：" + holdNames : "") + (restrictions.account_cooldowns ? " · 单账号冷却 " + restrictions.account_cooldowns + " 个" : "")),
          el("button", { class: "btn btn-secondary btn-sm", type: "button", disabled: state.observabilityLoading, onclick: function () { releaseRestrictionHolds(); } }, "解除暂停")
        )
      ));
    }

    root.appendChild(obsSectionTitle("模型 24h 免费窗口利用率（usage.quota）"));
    var windows = (doc.model_windows || []).slice(0, 8);
    if (!windows.length) {
      root.appendChild(el("div", { class: "hint", text: "暂无窗口数据：发生免费/促销模型请求后自动记录。" }));
    } else {
      var skipPct = (doc.settings && doc.settings.model_quota_skip_percent) || 0;
      root.appendChild(el("div", { class: "hint", text: skipPct > 0 ? "本地避让已开启：达到 " + skipPct + "% 的模型窗口会暂停到重置点。" : "本地阈值避让未开启（model_quota_skip_percent=0），此处仅作观测。" }));
      var wList = el("div", { class: "attention-list" });
      windows.forEach(function (w) {
        wList.appendChild(el("div", { class: "attention-item" },
          el("span", {}, el("strong", { text: (w.label || "凭证") + " · " + w.model }), " · 已用 " + w.percent + "% · 重置 " + fmtClock(w.reset_at)),
          el("span", { class: "badge " + (w.percent >= 90 ? "badge-partial" : "badge-none"), text: w.percent + "%" })
        ));
      });
      root.appendChild(wList);
    }

    root.appendChild(obsSectionTitle("目录变更摘要（对比历次 /v3/config）"));
    var changes = (doc.catalog_changes || []).slice(0, 8);
    if (!changes.length) {
      root.appendChild(el("div", { class: "hint", text: "尚未检测到模型目录新增、下架或能力变动。" }));
    } else {
      var cList = el("div", { class: "attention-list" });
      var kindLabel = { added: "新增", removed: "下架", changed: "变动" };
      changes.forEach(function (c) {
        cList.appendChild(el("div", { class: "attention-item" },
          el("span", {}, el("strong", { class: "badge " + (c.kind === "removed" ? "badge-partial" : "badge-none"), text: kindLabel[c.kind] || c.kind }),
            (c.site || "") + " · " + (c.model || "") + (c.detail ? " · " + c.detail : "")),
          el("span", { class: "hint", text: fmtClock(c.detected_at) })
        ));
      });
      root.appendChild(cList);
    }

    root.appendChild(obsSectionTitle("最近请求（仅元数据）"));
    var recent = (doc.recent || []).slice(0, 15);
    if (!recent.length) {
      root.appendChild(el("div", { class: "hint", text: "暂无 WorkBuddy 请求记录。" }));
    } else {
      var rList = el("div", { class: "attention-list" });
      recent.forEach(function (r) {
        var timing = r.stream && r.ttfb_ms ? ("TTFB " + r.ttfb_ms + "ms") : ("耗时 " + r.duration_ms + "ms");
        rList.appendChild(el("div", { class: "attention-item" },
          el("span", {}, el("strong", { text: r.model || "-" }), " · " + (r.credential_label || "凭证") + (r.stream ? " · 流式" : " · 非流式") + " · " + timing + (r.failure_kind ? " · " + r.failure_kind : "")),
          el("span", { class: "badge " + (r.ok ? "badge-ok" : "badge-failed"), text: String(r.status || "-") })
        ));
      });
      root.appendChild(rList);
    }
  }
  function renderOverview() {
    renderOverviewStats();
    renderOverviewAttention();
    renderProviderCards();
    renderOverviewAutomation();
    renderOverviewObservability();
  }

  async function toggleProvider(providerId, enabled) {
    if (state.providerSaving || !state.cfg) return;
    if (hasDirtyState()) {
      renderAll();
      showBanner("warn", "请先保存或还原未保存的修改，再启停供应商");
      return;
    }
    var meta = providerMeta(providerId);
    var current = ((state.cfg.disabled_providers || []).slice()).filter(function (id) { return id !== providerId; });
    if (!enabled) current.push(providerId);
    current = PROVIDER_ORDER.filter(function (id) { return current.indexOf(id) >= 0; });
    state.providerSaving = true;
    setBusy(true);
    try {
      await patchPluginConfig({ disabled_providers: current });
      showBanner("ok", (enabled ? "已启用 " : "已停用 ") + meta.name + "，正在热重载插件…", 0);
      await delay(1200);
      await loadAll({ silent: false });
      showBanner("ok", (enabled ? "已启用 " : "已停用 ") + meta.name + "，配置已生效");
    } catch (err) {
      setBannerError(err);
      renderAll();
    } finally {
      state.providerSaving = false;
      setBusy(false);
    }
  }

  // ---- accounts ------------------------------------------------------------

  function renderAccountFilters() {
    var root = $("accountFilters");
    if (root) clear(root);
  }

  function accountInitial(entry) {
    var name = String(entry.label || entry.name || entry.auth_id || entry.id || "?").trim();
    return name ? name.charAt(0).toUpperCase() : "?";
  }

  function accountBadges(entry) {
    var badges = [];
    if (entry.disabled) badges.push(el("span", { class: "badge badge-none", text: "已停用" }));
    if (entry.requires_sign_in) badges.push(el("span", { class: "badge badge-failed", text: "需要重新登录" }));
    if (entry.quota_blocked) badges.push(el("span", { class: "badge badge-partial", text: "额度受限" }));
    if (entry.unavailable) badges.push(el("span", { class: "badge badge-failed", text: "当前不可用" }));
    if (!entry.disabled && !entry.unavailable && String(entry.status || "").toLowerCase() === "error") {
      badges.push(el("span", { class: "badge badge-failed", text: "错误" }));
    }
    if (entry.runtime_only) badges.push(el("span", { class: "badge badge-none", text: "仅运行时" }));
    if (providerDisabledInCfg(entry.service)) badges.push(el("span", { class: "badge badge-none", text: "供应商已停用" }));
    return badges;
  }

  function renderAccountsTab() {
    if (!$("accountRows")) return;
    var root = $("accountRows");
    clear(root);
    var hint = $("accountSummaryHint");
    var providerId = validProvider(state.selectedProvider) ? state.selectedProvider : "workbuddy";
    var meta = providerMeta(providerId);
    var filtered = state.credentials.filter(function (entry) { return entry.service === providerId; });
    if (hint) {
      hint.textContent = filtered.length + " 个凭证 · " + (meta.multi ? "支持多个账号" : "单凭证，重复添加会替换");
    }
    if (!filtered.length) {
      root.appendChild(el("div", { class: "empty", text: "尚未添加 " + meta.name + " 凭证。请使用上方的添加按钮开始配置。" }));
      return;
    }
    filtered.forEach(function (entry) {
      var label = entry.label || entry.name || entry.id || (meta.name + " 账号");
      var fileLabel = entry.name || entry.id || "";
      var metaParts = [];
      if (entry.email && entry.email !== label) metaParts.push("邮箱 " + entry.email);
      if (entry.note) metaParts.push("备注 " + entry.note);
      if (entry.priority !== undefined && entry.priority !== null) metaParts.push("优先级 " + entry.priority);
      if (entry.last_refresh) metaParts.push("上次刷新 " + fmtDate(entry.last_refresh));
      else if (entry.updated_at || entry.modtime) metaParts.push("更新于 " + fmtDate(entry.updated_at || entry.modtime));

      var switchControl = makeSwitch(!entry.disabled, "启用或停用账号 " + label, function (checked) {
        setCredentialDisabled(entry, checked);
      });
      var refreshBtn = el("button", {
        class: "btn btn-ghost btn-sm", type: "button", disabled: state.accountBusy, dataset: { accountBtn: "1" },
        onclick: function () { refreshCredential(entry); }
      }, el("span", { class: "btn-icon", text: "↻" }), el("span", { text: "刷新" }));
      var deleteBtn = el("button", {
        class: "btn btn-ghost btn-sm", type: "button", disabled: state.accountBusy, dataset: { accountBtn: "1" },
        onclick: function () { deleteCredential(entry); }
      }, el("span", { text: "删除" }));

      root.appendChild(el("article", { class: "account-row" + (entry.disabled ? " disabled" : "") },
        el("div", { class: "account-row-head" },
          el("div", { class: "account-main" },
            el("div", { class: "account-avatar", text: accountInitial(entry) }),
            el("div", {},
              el("div", { class: "account-title", text: label }),
              el("div", { class: "account-sub", text: meta.name + (fileLabel ? " · " + fileLabel : "") })
            )
          ),
          el("div", { class: "account-badges" }, accountBadges(entry))
        ),
        metaParts.length ? el("div", { class: "account-meta" }, metaParts.map(function (part) {
          return el("span", { text: part });
        })) : null,
        entry.status_message ? el("div", { class: "account-note", text: entry.status_message }) : null,
        el("div", { class: "account-actions" },
          el("span", { class: "toggle-label" }, switchControl, el("span", { text: entry.disabled ? "已停用" : "已启用" })),
          refreshBtn,
          deleteBtn
        )
      ));
    });
  }

  async function reloadAfterAccountChange() {
    if (!hasDirtyState()) {
      await loadAll({ silent: true });
      return;
    }
    var doc = await mgmtFetch(CREDENTIALS_PATH);
    state.credentials = normalizeCredentials(doc);
    renderAll();
  }

  async function setCredentialDisabled(entry, enabled) {
    if (state.accountBusy) return;
    state.accountBusy = true;
    setBusy(true);
    try {
      await mgmtFetch(CREDENTIAL_STATUS_PATH, {
        method: "PATCH",
        body: JSON.stringify({ name: entry.name || entry.id, auth_index: entry.auth_index, disabled: !enabled })
      });
      await reloadAfterAccountChange();
      showBanner("ok", (entry.label || entry.name || "账号") + (enabled ? " 已启用" : " 已停用"));
    } catch (err) {
      setBannerError(err);
      renderAccountsTab();
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  async function refreshCredential(entry) {
    if (state.accountBusy) return;
    state.accountBusy = true;
    setBusy(true);
    showBanner("ok", "正在刷新账号：" + (entry.label || entry.name || "账号") + "…", 0);
    try {
      await mgmtFetch(CREDENTIAL_REFRESH_PATH, {
        method: "POST",
        body: JSON.stringify({ name: entry.name || entry.id, auth_index: entry.auth_index })
      });
      await reloadAfterAccountChange();
      showBanner("ok", "账号已刷新");
    } catch (err) {
      setBannerError(err);
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  async function deleteCredential(entry) {
    if (state.accountBusy) return;
    var label = entry.label || entry.name || entry.id || "账号";
    var confirmed = await confirmAction("删除账号", "确定删除账号「" + label + "」吗？此操作会删除对应的凭证文件，且无法在本页撤销。", "删除账号");
    if (!confirmed) return;
    state.accountBusy = true;
    setBusy(true);
    try {
      var name = encodeURIComponent(entry.name || entry.id || "");
      await mgmtFetch(CREDENTIALS_PATH + "?name=" + name, { method: "DELETE" });
      await reloadAfterAccountChange();
      showBanner("ok", "账号已删除：" + label);
    } catch (err) {
      setBannerError(err);
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  async function submitSenseNovaKey(event) {
    if (event) event.preventDefault();
    if (state.accountBusy) return;
    var keyInput = $("senseKey");
    var apiKey = trim(keyInput ? keyInput.value : "");
    if (!apiKey) {
      showBanner("err", "请输入 SenseNova API Key");
      return;
    }
    var payload = { api_key: apiKey };
    var label = trim($("senseLabel") ? $("senseLabel").value : "");
    var baseURL = trim($("senseBase") ? $("senseBase").value : "");
    if (label) payload.label = label;
    if (baseURL) payload.base_url = baseURL;
    state.accountBusy = true;
    setBusy(true);
    try {
      var resp = await mgmtFetch(SENSENOVA_ACCOUNTS_PATH, { method: "POST", body: JSON.stringify(payload) });
      if (keyInput) keyInput.value = "";
      if ($("senseNovaKeyPanel")) $("senseNovaKeyPanel").hidden = true;
      if ($("btnShowSenseForm")) $("btnShowSenseForm").setAttribute("aria-expanded", "false");
      await reloadAfterAccountChange();
      var savedLabel = resp && (resp.label || resp.name) ? (resp.label || resp.name) : "SenseNova 凭证";
      showBanner("ok", "已保存 " + savedLabel);
    } catch (err) {
      setBannerError(err);
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  async function submitModelScopeToken(event) {
    if (event) event.preventDefault();
    if (state.accountBusy) return;
    var tokenInput = $("modelScopeToken");
    var apiKey = trim(tokenInput ? tokenInput.value : "");
    if (!apiKey) {
      showBanner("err", "请输入 ModelScope Access Token");
      return;
    }
    var payload = { api_key: apiKey };
    var label = trim($("modelScopeLabel") ? $("modelScopeLabel").value : "");
    var baseURL = trim($("modelScopeBase") ? $("modelScopeBase").value : "");
    if (label) payload.label = label;
    if (baseURL) payload.base_url = baseURL;
    state.accountBusy = true;
    setBusy(true);
    try {
      var resp = await mgmtFetch(MODELSCOPE_ACCOUNTS_PATH, { method: "POST", body: JSON.stringify(payload) });
      if (tokenInput) tokenInput.value = "";
      if ($("modelScopeTokenPanel")) $("modelScopeTokenPanel").hidden = true;
      if ($("btnShowModelScopeForm")) $("btnShowModelScopeForm").setAttribute("aria-expanded", "false");
      await reloadAfterAccountChange();
      var savedLabel = resp && (resp.label || resp.name) ? (resp.label || resp.name) : "ModelScope 凭证";
      showBanner("ok", "已保存 " + savedLabel);
    } catch (err) {
      setBannerError(err);
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  async function submitOpenCodeGoKey(event) {
    if (event) event.preventDefault();
    if (state.accountBusy) return;
    var keyInput = $("openCodeGoKey");
    var apiKey = trim(keyInput ? keyInput.value : "");
    if (!apiKey) {
      showBanner("err", "请输入 OpenCode Go API Key");
      return;
    }
    var payload = { api_key: apiKey };
    var label = trim($("openCodeGoLabel") ? $("openCodeGoLabel").value : "");
    if (label) payload.label = label;
    state.accountBusy = true;
    setBusy(true);
    try {
      var resp = await mgmtFetch(OPENCODE_GO_ACCOUNTS_PATH, { method: "POST", body: JSON.stringify(payload) });
      if (keyInput) keyInput.value = "";
      if ($("openCodeGoKeyPanel")) $("openCodeGoKeyPanel").hidden = true;
      if ($("btnShowOpenCodeGoKeyForm")) $("btnShowOpenCodeGoKeyForm").setAttribute("aria-expanded", "false");
      await reloadAfterAccountChange();
      var savedLabel = resp && (resp.label || resp.name) ? (resp.label || resp.name) : "OpenCode Go 凭证";
      showBanner("ok", "已保存 " + savedLabel);
    } catch (err) {
      setBannerError(err);
    } finally {
      state.accountBusy = false;
      setBusy(false);
    }
  }

  // ---- OAuth flows ---------------------------------------------------------

  function showOAuthFlow(title, text, url) {
    var box = $("oauthFlow");
    if (!box) return;
    box.hidden = false;
    if ($("oauthFlowTitle")) $("oauthFlowTitle").textContent = title || "";
    if ($("oauthFlowText")) $("oauthFlowText").textContent = text || "";
    var link = $("oauthFlowLink");
    if (link) {
      if (url) {
        link.href = url;
        link.hidden = false;
      } else {
        link.hidden = true;
        link.removeAttribute("href");
      }
    }
  }

  function hideOAuthFlow() {
    var box = $("oauthFlow");
    if (box) box.hidden = true;
    var link = $("oauthFlowLink");
    if (link) { link.hidden = true; link.removeAttribute("href"); }
  }

  function cancelOAuthFlow(silent) {
    var flow = state.oauthFlow;
    state.oauthFlow = null;
    if (flow) {
      flow.cancelled = true;
      if (flow.timer) { clearTimeout(flow.timer); flow.timer = null; }
      if (!silent && flow.state) {
        mgmtFetch(OAUTH_SESSION_PATH + "?state=" + encodeURIComponent(flow.state), { method: "DELETE" }).catch(function () {});
      }
      if (flow.popup && !flow.popup.closed) {
        try { flow.popup.close(); } catch (e) { /* ignore */ }
      }
    }
    state.oauthBusy = false;
    hideOAuthFlow();
    if (!silent) setBusy(false);
    updateControls();
  }

  async function startOAuth(providerId) {
    if (state.oauthBusy) return;
    var meta = providerMeta(providerId);
    state.oauthBusy = true;
    setBusy(true);
    var popup = null;
    if (meta.auth === "oauth") {
      try { popup = window.open("about:blank", "_blank"); } catch (e) { popup = null; }
    }
    showOAuthFlow("正在启动 " + meta.name + " 登录…", "正在向 CPA 申请登录会话…", "");
    try {
      var resp = await mgmtFetch(OAUTH_START_PATH, {
        method: "POST",
        body: JSON.stringify({ provider: providerId, is_webui: true })
      });
      if (!resp || !resp.state) throw new Error("CPA 未返回登录会话");
      if (popup && resp.url) {
        try { popup.location.href = resp.url; } catch (e) { /* link below is the fallback */ }
      }
      state.oauthFlow = { provider: providerId, state: resp.state, timer: null, popup: popup, cancelled: false, startedAt: Date.now() };
      if (meta.auth === "keyless") {
        showOAuthFlow("正在创建 " + meta.name + " 凭证…", "免密公共凭证会自动完成，无需浏览器操作。", "");
      } else {
        showOAuthFlow("等待 " + meta.name + " 授权", "请在登录页面完成授权；完成后本页会自动刷新账号列表。", resp.url || "");
      }
      state.oauthFlow.timer = setTimeout(pollOAuthFlow, meta.auth === "keyless" ? 200 : 1200);
    } catch (err) {
      if (popup && !popup.closed) {
        try { popup.close(); } catch (e) { /* ignore */ }
      }
      cancelOAuthFlow(true);
      setBannerError(err);
      setBusy(false);
    }
  }

  async function pollOAuthFlow() {
    var flow = state.oauthFlow;
    if (!flow || flow.cancelled) return;
    var meta = providerMeta(flow.provider);
    if (flow.startedAt && Date.now() - flow.startedAt > 300000) {
      cancelOAuthFlow(true);
      showBanner("err", meta.name + " 登录超时，请重新发起");
      setBusy(false);
      return;
    }
    try {
      var resp = await mgmtFetch(OAUTH_STATUS_PATH + "?state=" + encodeURIComponent(flow.state));
      if (state.oauthFlow !== flow || flow.cancelled) return;
      var status = resp && resp.status;
      if (status === "ok") {
        state.oauthFlow = null;
        hideOAuthFlow();
        state.oauthBusy = false;
        await reloadAfterAccountChange();
        showBanner("ok", meta.name + " 账号已添加");
        setBusy(false);
        updateControls();
        return;
      }
      if (status === "error") {
        var message = resp && resp.error ? resp.error : "登录失败";
        cancelOAuthFlow(true);
        showBanner("err", meta.name + " 登录失败：" + message);
        setBusy(false);
        return;
      }
      flow.timer = setTimeout(pollOAuthFlow, 1500);
    } catch (err) {
      if (err instanceof AuthError) {
        cancelOAuthFlow(true);
        setBannerError(err);
        setBusy(false);
        return;
      }
      if (state.oauthFlow === flow && !flow.cancelled) {
        flow.timer = setTimeout(pollOAuthFlow, 2500);
      }
    }
  }

  // ---- models --------------------------------------------------------------

  function modelDraftIsDisabled(providerId, modelId) {
    if (!state.modelDraft) return false;
    var id = lower(modelId);
    var key = providerId + ":" + id;
    if (state.modelDraft.disabledModels.indexOf(key) >= 0) return true;
    var exKey = providerExcludeKey(providerId);
    var ex = state.modelDraft.exclude[exKey] || [];
    return ex.indexOf(id) >= 0;
  }

  function modelDraftReasons(providerId, modelId) {
    var reasons = [];
    if (!state.modelDraft) return reasons;
    var id = lower(modelId);
    var key = providerId + ":" + id;
    if (state.modelDraft.disabledModels.indexOf(key) >= 0) reasons.push("已停用");
    var exKey = providerExcludeKey(providerId);
    if ((state.modelDraft.exclude[exKey] || []).indexOf(id) >= 0) reasons.push("配置排除");
    return reasons;
  }

  var MODEL_CONTEXT_MIN = { "32k": 32000, "128k": 128000, "256k": 256000 };
  var MODEL_FAILURE_LABELS = {
    model_unavailable: "模型无法访问",
    rate_limited: "请求被限流，请稍后重试",
    auth: "凭证或授权异常",
    timeout: "测试超时",
    network: "网络连接失败",
    server: "上游服务暂时不可用",
    invalid_response: "模型返回内容异常",
    config: "模型或供应商已停用",
    no_credential: "没有可用凭证",
    unknown: "测试失败"
  };

  function modelDraftDisabledKind(providerId, modelId) {
    if (!state.modelDraft) return "none";
    var id = lower(modelId);
    var manual = state.modelDraft.disabledModels.indexOf(providerId + ":" + id) >= 0;
    var exKey = providerExcludeKey(providerId);
    var excluded = (state.modelDraft.exclude[exKey] || []).indexOf(id) >= 0;
    if (manual && excluded) return "both";
    if (manual) return "manual";
    if (excluded) return "exclude";
    return "none";
  }

  function modelTestFailureKind(result) {
    if (!result || result.ok || result.running) return "";
    var kind = lower(result.failure_kind || "");
    if (kind) return kind;
    if (result.status === 429) return "rate_limited";
    if (result.status === 401 || result.status === 403) return "auth";
    if (result.status === 408 || result.status === 504) return "timeout";
    if (result.status >= 500) return "server";
    return "unknown";
  }

  function modelTestCategory(result) {
    if (!result) return "untested";
    if (result.running) return "running";
    if (result.ok) return "passed";
    return modelTestFailureKind(result) === "model_unavailable" ? "unavailable" : "failed";
  }

  function modelTestFailureLabel(result) {
    var kind = modelTestFailureKind(result);
    return MODEL_FAILURE_LABELS[kind] || MODEL_FAILURE_LABELS.unknown;
  }

  function modelContextMatches(value) {
    if (state.modelContext === "any") return true;
    var n = Number(value || 0);
    if (state.modelContext === "unknown") return !isFinite(n) || n <= 0;
    var minimum = MODEL_CONTEXT_MIN[state.modelContext];
    return isFinite(n) && n >= minimum;
  }

  function modelMatchesFilters(providerId, model, overrides) {
    var status = overrides && overrides.status !== undefined ? overrides.status : state.modelStatus;
    var search = lower(state.modelSearch);
    if (search && lower(model.id).indexOf(search) < 0 && lower(model.name).indexOf(search) < 0) return false;
    var disabled = modelDraftIsDisabled(providerId, model.id);
    if (status === "enabled" && disabled) return false;
    if (status === "disabled" && !disabled) return false;
    if (state.modelCapabilities.reasoning && !model.reasoning) return false;
    if (state.modelCapabilities.images && !model.supports_images) return false;
    if (!modelContextMatches(model.context_length)) return false;
    if (state.modelDisabledReason !== "any" && modelDraftDisabledKind(providerId, model.id) !== state.modelDisabledReason) return false;
    if (state.modelTestFilter !== "all") {
      var category = modelTestCategory(state.modelTestResults[modelTestKey(providerId, model.id)]);
      if (category !== state.modelTestFilter) return false;
    }
    return true;
  }

  function filteredModelsForProvider(providerId) {
    return (providerCatalog(providerId).models || []).filter(function (model) {
      return modelMatchesFilters(providerId, model);
    });
  }

  function visibleModelEntries() {
    var entries = [];
    PROVIDER_ORDER.forEach(function (providerId) {
      if (state.modelFilter !== "all" && state.modelFilter !== providerId) return;
      filteredModelsForProvider(providerId).forEach(function (model) {
        entries.push({ provider: providerId, model: model, key: modelTestKey(providerId, model.id) });
      });
    });
    return entries;
  }

  function modelStatusCounts() {
    var counts = { all: 0, enabled: 0, disabled: 0 };
    PROVIDER_ORDER.forEach(function (providerId) {
      if (state.modelFilter !== "all" && state.modelFilter !== providerId) return;
      (providerCatalog(providerId).models || []).forEach(function (model) {
        if (!modelMatchesFilters(providerId, model, { status: "all" })) return;
        counts.all++;
        if (modelDraftIsDisabled(providerId, model.id)) counts.disabled++;
        else counts.enabled++;
      });
    });
    return counts;
  }

  function modelScopeTotal() {
    var total = 0;
    PROVIDER_ORDER.forEach(function (providerId) {
      if (state.modelFilter !== "all" && state.modelFilter !== providerId) return;
      total += (providerCatalog(providerId).models || []).length;
    });
    return total;
  }

  function modelAdvancedActiveCount() {
    var count = 0;
    if (state.modelCapabilities.reasoning) count++;
    if (state.modelCapabilities.images) count++;
    if (state.modelContext !== "any") count++;
    if (state.modelDisabledReason !== "any") count++;
    if (state.modelTestFilter !== "all") count++;
    return count;
  }

  function hasModelFilters() {
    return !!lower(state.modelSearch) || state.modelStatus !== "all" || modelAdvancedActiveCount() > 0;
  }

  function clearModelFilters() {
    state.modelSearch = "";
    state.modelStatus = "all";
    state.modelCapabilities = { reasoning: false, images: false };
    state.modelContext = "any";
    state.modelDisabledReason = "any";
    state.modelTestFilter = "all";
    syncModelRoute();
    renderModels();
  }

  function applyModelFilterChange() {
    syncModelRoute();
    renderModels();
  }

  function removeModelFilter(kind, value) {
    if (kind === "status") state.modelStatus = "all";
    else if (kind === "capability" && value === "reasoning") state.modelCapabilities.reasoning = false;
    else if (kind === "capability" && value === "image") state.modelCapabilities.images = false;
    else if (kind === "context") state.modelContext = "any";
    else if (kind === "reason") state.modelDisabledReason = "any";
    else if (kind === "test") state.modelTestFilter = "all";
    else if (kind === "search") state.modelSearch = "";
    applyModelFilterChange();
  }

  function syncModelFilterControls() {
    var search = $("modelSearch");
    if (search && search.value !== state.modelSearch) search.value = state.modelSearch;
    var reasoning = $("modelCapReasoning");
    if (reasoning) reasoning.checked = !!state.modelCapabilities.reasoning;
    var images = $("modelCapImages");
    if (images) images.checked = !!state.modelCapabilities.images;
    var context = $("modelContextFilter");
    if (context) context.value = state.modelContext;
    var reason = $("modelDisabledReasonFilter");
    if (reason) reason.value = state.modelDisabledReason;
    var test = $("modelTestFilter");
    if (test) test.value = state.modelTestFilter;
    var panel = $("modelAdvancedPanel");
    if (panel) panel.hidden = !state.modelAdvancedOpen;
    var trigger = $("btnModelAdvanced");
    if (trigger) trigger.setAttribute("aria-expanded", state.modelAdvancedOpen ? "true" : "false");
    var count = $("modelAdvancedCount");
    if (count) {
      var active = modelAdvancedActiveCount();
      count.textContent = String(active);
      count.hidden = active <= 0;
    }
    var clearBtn = $("btnClearModelFilters");
    if (clearBtn) clearBtn.hidden = !hasModelFilters();
  }

  function renderModelStatusTabs() {
    var root = $("modelStatusTabs");
    if (!root) return;
    clear(root);
    var counts = modelStatusCounts();
    var items = [
      { id: "all", name: "全部", count: counts.all },
      { id: "enabled", name: "已启用", count: counts.enabled },
      { id: "disabled", name: "已停用", count: counts.disabled }
    ];
    items.forEach(function (item) {
      var active = state.modelStatus === item.id;
      root.appendChild(el("button", {
        class: "segmented-btn" + (active ? " active" : ""), type: "button", "aria-pressed": active ? "true" : "false",
        onclick: function () {
          state.modelStatus = item.id;
          applyModelFilterChange();
        }
      }, el("span", { text: item.name }), el("span", { class: "count", text: String(item.count) })));
    });
  }

  function renderModelActiveFilters() {
    var root = $("modelActiveFilters");
    if (!root) return;
    clear(root);
    var items = [];
    if (lower(state.modelSearch)) items.push({ kind: "search", value: "search", label: "搜索：" + state.modelSearch });
    if (state.modelStatus !== "all") items.push({ kind: "status", value: state.modelStatus, label: state.modelStatus === "enabled" ? "已启用" : "已停用" });
    if (state.modelCapabilities.reasoning) items.push({ kind: "capability", value: "reasoning", label: "推理" });
    if (state.modelCapabilities.images) items.push({ kind: "capability", value: "image", label: "图片" });
    if (state.modelContext !== "any") items.push({ kind: "context", value: state.modelContext, label: "上下文 " + (state.modelContext === "unknown" ? "未知" : "≥ " + state.modelContext.toUpperCase()) });
    if (state.modelDisabledReason !== "any") items.push({ kind: "reason", value: state.modelDisabledReason, label: { manual: "手动停用", exclude: "配置排除", both: "两种停用原因" }[state.modelDisabledReason] });
    if (state.modelTestFilter !== "all") items.push({ kind: "test", value: state.modelTestFilter, label: { passed: "测试通过", unavailable: "无法访问", failed: "其他失败", untested: "未测试" }[state.modelTestFilter] });
    root.hidden = items.length === 0;
    items.forEach(function (item) {
      root.appendChild(el("button", {
        class: "model-active-filter", type: "button", title: "移除筛选：" + item.label,
        onclick: function () { removeModelFilter(item.kind, item.value); }
      }, el("span", { text: item.label }), el("span", { class: "remove", text: "×" })));
    });
  }

  function renderModelFilters() {
    var root = $("modelFilters");
    if (!root) return;
    clear(root);
    var totalAll = 0;
    var enabledAll = 0;
    var counts = {};
    PROVIDER_ORDER.forEach(function (id) {
      var models = providerCatalog(id).models || [];
      var enabled = 0;
      models.forEach(function (model) {
        totalAll++;
        if (!modelDraftIsDisabled(id, model.id)) enabled++;
      });
      enabledAll += enabled;
      counts[id] = { enabled: enabled, total: models.length };
    });
    var items = [{ id: "all", name: "全部", enabled: enabledAll, total: totalAll }];
    PROVIDER_ORDER.forEach(function (id) {
      items.push({ id: id, name: providerMeta(id).name, enabled: counts[id].enabled, total: counts[id].total });
    });
    items.forEach(function (item) {
      var active = state.modelFilter === item.id;
      root.appendChild(el("button", {
        class: "chip-tab" + (active ? " active" : ""), type: "button", role: "tab",
        "aria-selected": active ? "true" : "false",
        onclick: function () {
          state.modelFilter = item.id;
          applyModelFilterChange();
        }
      }, el("span", { text: item.name }), el("span", { class: "count", text: item.enabled + "/" + item.total })));
    });
  }

  function applyModelDraftStateTo(draft, providerId, modelId, disabled) {
    var id = lower(modelId);
    var key = providerId + ":" + id;
    var list = draft.disabledModels;
    var exKey = providerExcludeKey(providerId);
    var ex = draft.exclude[exKey] || [];
    if (disabled) {
      if (list.indexOf(key) >= 0) return false;
      list.push(key);
      return true;
    }
    var nextList = list.filter(function (item) { return item !== key; });
    var nextEx = ex.filter(function (item) { return item !== id; });
    var changed = nextList.length !== list.length || nextEx.length !== ex.length;
    draft.disabledModels = nextList;
    draft.exclude[exKey] = nextEx;
    return changed;
  }

  function modelConfigPatch(draft) {
    return {
      disabled_models: draft.disabledModels.slice(),
      exclude_models: draft.exclude.workbuddy.slice(),
      sensenova: { exclude_models: draft.exclude.sensenova.slice() },
      modelscope: { exclude_models: draft.exclude.modelscope.slice() },
      opencode_zen: { exclude_models: draft.exclude.opencode_zen.slice() },
      opencode_go: { exclude_models: draft.exclude.opencode_go.slice() },
      minimax_code: { exclude_models: draft.exclude.minimax_code.slice() },
      aistudio2api: { exclude_models: draft.exclude.aistudio2api.slice() }
    };
  }

  async function commitModelDraft(nextDraft, message, undoMessage) {
    if (state.modelsSaving || !nextDraft) return false;
    var previous = state.modelDraft ? clone(state.modelDraft) : null;
    state.modelUndo = null;
    state.modelDraft = clone(nextDraft);
    state.modelsSaving = true;
    setBusy(true);
    renderModels();
    updateControls();
    try {
      await patchPluginConfig(modelConfigPatch(nextDraft));
      showBanner("ok", "模型设置已保存，正在热重载插件…", 0);
      await delay(1200);
      await loadAll({ silent: false });
      if (undoMessage && previous) {
        var sticky = $("banner");
        if (sticky) sticky.hidden = true;
        if (state.bannerTimer) { clearTimeout(state.bannerTimer); state.bannerTimer = null; }
        state.modelUndo = { draft: previous, message: undoMessage };
        showActionToast("ok", message + "，已实时生效", "撤销", undoLastModelAction, 10000);
      } else {
        showBanner("ok", message);
      }
      return true;
    } catch (err) {
      state.modelDraft = previous;
      setBannerError(err);
      renderModels();
      updateControls();
      return false;
    } finally {
      state.modelsSaving = false;
      setBusy(false);
      renderModels();
      updateControls();
    }
  }

  function undoLastModelAction() {
    var undo = state.modelUndo;
    if (!undo || !undo.draft || state.modelsSaving) return;
    state.modelUndo = null;
    void commitModelDraft(undo.draft, undo.message || "已撤销上次模型操作", "");
  }

  function setModelDisabled(providerId, modelId, disabled) {
    if (state.modelsSaving || state.modelTesting || !state.modelDraft) return;
    var nextDraft = clone(state.modelDraft);
    if (!applyModelDraftStateTo(nextDraft, providerId, modelId, disabled)) {
      renderModels();
      updateControls();
      return;
    }
    var action = disabled ? "停用 " : "启用 ";
    void commitModelDraft(nextDraft, "已" + action + modelId, "已撤销" + action + modelId);
  }

  // ---- model self-test -----------------------------------------------------

  function modelTestKey(providerId, modelId) {
    return providerId + ":" + lower(modelId);
  }

  function isModelSelected(providerId, modelId) {
    return (state.modelSelected || []).indexOf(modelTestKey(providerId, modelId)) >= 0;
  }

  function toggleModelSelection(providerId, modelId, checked) {
    var key = modelTestKey(providerId, modelId);
    var list = state.modelSelected || (state.modelSelected = []);
    var idx = list.indexOf(key);
    if (checked && idx < 0) list.push(key);
    if (!checked && idx >= 0) list.splice(idx, 1);
    renderModels();
    updateControls();
  }

  function selectedModelEntries() {
    var seen = {};
    var out = [];
    (state.modelSelected || []).forEach(function (key) {
      if (seen[key]) return;
      seen[key] = true;
      var parts = modelKeyParts(key);
      var model = modelCatalogEntry(parts.provider, parts.model);
      if (model) out.push({ provider: parts.provider, model: model, key: key });
    });
    return out;
  }

  function selectedProviderIds(entries) {
    var present = {};
    entries.forEach(function (entry) { present[entry.provider] = true; });
    return PROVIDER_ORDER.filter(function (providerId) { return !!present[providerId]; });
  }

  function pruneModelSelection() {
    var allowed = {};
    PROVIDER_ORDER.forEach(function (providerId) {
      (providerCatalog(providerId).models || []).forEach(function (model) {
        allowed[modelTestKey(providerId, model.id)] = true;
      });
    });
    state.modelSelected = (state.modelSelected || []).filter(function (key) { return !!allowed[key]; });
  }

  function applyVisibleSelection(entries, checked) {
    var visible = {};
    entries.forEach(function (entry) { visible[entry.key] = true; });
    var current = state.modelSelected || [];
    if (checked) {
      var existing = {};
      current.forEach(function (key) { existing[key] = true; });
      entries.forEach(function (entry) {
        if (existing[entry.key]) return;
        current.push(entry.key);
        existing[entry.key] = true;
      });
      state.modelSelected = current;
    } else {
      state.modelSelected = current.filter(function (key) { return !visible[key]; });
    }
    renderModels();
    updateControls();
  }

  function setAllVisibleSelected(checked) {
    applyVisibleSelection(visibleModelEntries(), checked);
  }

  function setGroupVisibleSelected(providerId, checked) {
    var entries = visibleModelEntries().filter(function (entry) { return entry.provider === providerId; });
    applyVisibleSelection(entries, checked);
  }

  function clearModelSelection() {
    state.modelSelected = [];
    renderModels();
    updateControls();
  }

  function keepOnlyPlan(providerId, selectedModels) {
    var selected = {};
    selectedModels.forEach(function (model) { selected[lower(model.id)] = true; });
    var enableTargets = [];
    var disableOthers = [];
    (providerCatalog(providerId).models || []).forEach(function (model) {
      var disabled = modelDraftIsDisabled(providerId, model.id);
      if (selected[lower(model.id)]) {
        if (disabled) enableTargets.push(model);
      } else if (!disabled) {
        disableOthers.push(model);
      }
    });
    return { enableTargets: enableTargets, disableOthers: disableOthers };
  }

  function keepModelsMessage(providerId, selectedCount, plan) {
    var details = [];
    if (plan.enableTargets.length) details.push("启用 " + plan.enableTargets.length + " 个");
    if (plan.disableOthers.length) details.push("停用 " + plan.disableOthers.length + " 个");
    var message = providerMeta(providerId).name + " 已仅保留 " + selectedCount + " 个模型";
    return details.length ? message + "（" + details.join("，") + "）" : message;
  }

  function keepProviderModels(providerId, selectedModels) {
    if (state.modelsSaving || state.modelTesting || !selectedModels.length || !state.modelDraft) return false;
    var plan = keepOnlyPlan(providerId, selectedModels);
    var changed = plan.enableTargets.length + plan.disableOthers.length;
    if (!changed) {
      showBanner("warn", providerMeta(providerId).name + " 已经是该保留结果");
      return false;
    }
    var nextDraft = clone(state.modelDraft);
    plan.enableTargets.forEach(function (model) { applyModelDraftStateTo(nextDraft, providerId, model.id, false); });
    plan.disableOthers.forEach(function (model) { applyModelDraftStateTo(nextDraft, providerId, model.id, true); });
    var message = keepModelsMessage(providerId, selectedModels.length, plan);
    void commitModelDraft(nextDraft, message, "已撤销 " + providerMeta(providerId).name + " 的仅保留操作");
    return true;
  }

  function keepSingleModel(providerId, modelId) {
    var model = modelCatalogEntry(providerId, modelId);
    if (model) keepProviderModels(providerId, [model]);
  }

  function keepSelectedModels() {
    var entries = selectedModelEntries();
    if (!entries.length) {
      showBanner("warn", "请先勾选要保留的模型");
      return;
    }
    var providers = selectedProviderIds(entries);
    if (providers.length !== 1) {
      showBanner("warn", "仅保留所选只支持单个厂商；请在同一厂商内选择要保留的模型");
      return;
    }
    var providerId = providers[0];
    var models = entries.filter(function (entry) { return entry.provider === providerId; }).map(function (entry) { return entry.model; });
    keepProviderModels(providerId, models);
  }

  function enableSelectedModels() {
    if (state.modelsSaving || state.modelTesting || !state.modelDraft) return;
    var entries = selectedModelEntries();
    if (!entries.length) {
      showBanner("warn", "请先勾选要启用的模型");
      return;
    }
    var nextDraft = clone(state.modelDraft);
    var changed = 0;
    entries.forEach(function (entry) {
      if (applyModelDraftStateTo(nextDraft, entry.provider, entry.model.id, false)) changed++;
    });
    if (!changed) {
      showBanner("warn", "选中的模型均已启用");
      return;
    }
    void commitModelDraft(nextDraft, "已启用 " + changed + " 个模型", "已撤销启用 " + changed + " 个模型");
  }

  function disableSelectedModels() {
    if (state.modelsSaving || state.modelTesting || !state.modelDraft) return;
    var entries = selectedModelEntries();
    if (!entries.length) {
      showBanner("warn", "请先勾选要停用的模型");
      return;
    }
    var nextDraft = clone(state.modelDraft);
    var changed = 0;
    entries.forEach(function (entry) {
      if (applyModelDraftStateTo(nextDraft, entry.provider, entry.model.id, true)) changed++;
    });
    if (!changed) {
      showBanner("warn", "选中的模型均已停用");
      return;
    }
    void commitModelDraft(nextDraft, "已停用 " + changed + " 个模型", "已撤销停用 " + changed + " 个模型");
  }

  function modelTestTriedNote(result) {
    var tried = Number(result && result.tried);
    return isFinite(tried) && tried > 1 ? "已尝试 " + tried + " 个凭证" : "";
  }

  function modelTestSummary(result) {
    if (result.running) return "测试中…";
    var triedNote = modelTestTriedNote(result);
    if (result.ok) {
      var parts = [];
      if (typeof result.latency_ms === "number") parts.push(result.latency_ms + "ms");
      if (result.reply) parts.push("回复：" + result.reply);
      if (triedNote) parts.push("尝试 " + Number(result.tried) + " 个凭证后通过");
      return parts.length ? "✓ " + parts.join(" · ") : "✓ 通过";
    }
    var kind = modelTestFailureKind(result);
    var label = modelTestFailureLabel(result);
    var suffix = triedNote ? "（" + triedNote + "）" : "";
    if ((kind === "unknown" || kind === "config" || kind === "no_credential") && result.error) return "✗ " + label + "：" + result.error + suffix;
    return "✗ " + label + suffix;
  }

  function modelTestResultNode(result) {
    var category = modelTestCategory(result);
    return el("div", {
      class: "model-test-result" + (category === "running" ? " running" : category === "passed" ? " ok" : category === "unavailable" ? " unavailable" : " fail"),
      text: modelTestSummary(result)
    });
  }

  function modelKeyParts(key) {
    var idx = key.indexOf(":");
    return { provider: key.slice(0, idx), model: key.slice(idx + 1) };
  }

  function modelCatalogEntry(providerId, modelId) {
    var models = providerCatalog(providerId).models || [];
    var wanted = lower(modelId);
    for (var i = 0; i < models.length; i++) if (lower(models[i].id) === wanted) return models[i];
    return null;
  }

  function eligibleTestJobs(jobs) {
    var seen = {};
    var eligible = [];
    var skipped = 0;
    jobs.forEach(function (job) {
      var key = modelTestKey(job.provider, job.model);
      if (seen[key]) return;
      seen[key] = true;
      var entry = modelCatalogEntry(job.provider, job.model);
      if (!entry || !providerEnabledInCfg(job.provider) || modelDraftIsDisabled(job.provider, entry.id)) {
        skipped++;
        return;
      }
      eligible.push({ provider: job.provider, model: entry.id });
    });
    return { jobs: eligible, skipped: skipped };
  }

  function summarizeModelTestResults(results) {
    var summary = { total: 0, passed: 0, unavailable: 0, failed: 0, running: 0 };
    Object.keys(results || {}).forEach(function (key) {
      var category = modelTestCategory(results[key]);
      summary.total++;
      if (category === "passed") summary.passed++;
      else if (category === "unavailable") summary.unavailable++;
      else if (category === "failed") summary.failed++;
      else if (category === "running") summary.running++;
    });
    return summary;
  }

  function unavailableModelsFromRun() {
    var run = state.modelTestRun;
    if (!run || !run.results) return [];
    var out = [];
    Object.keys(run.results).forEach(function (key) {
      if (modelTestCategory(run.results[key]) !== "unavailable") return;
      var parts = modelKeyParts(key);
      var entry = modelCatalogEntry(parts.provider, parts.model);
      if (!entry || modelDraftIsDisabled(parts.provider, entry.id)) return;
      out.push({ provider: parts.provider, model: entry.id, key: key });
    });
    return out;
  }

  function disableUnavailableFromRun() {
    if (state.modelsSaving || state.modelTesting || !state.modelDraft) return;
    var targets = unavailableModelsFromRun();
    if (!targets.length) { showBanner("warn", "本次测试没有可禁用的无法访问模型"); return; }
    var nextDraft = clone(state.modelDraft);
    var changed = 0;
    targets.forEach(function (item) {
      if (applyModelDraftStateTo(nextDraft, item.provider, item.model, true)) changed++;
    });
    if (!changed) {
      showBanner("warn", "本次测试没有可停用的无法访问模型");
      return;
    }
    void commitModelDraft(nextDraft, "已停用 " + changed + " 个无法访问模型", "已撤销停用 " + changed + " 个无法访问模型");
  }

  async function runModelTests(jobs, label, options) {
    if (state.modelTesting || !jobs.length) return;
    var opts = options || {};
    var trackRun = !!opts.trackRun;
    var runResults = {};
    state.modelUndo = null;
    state.modelTesting = true;
    state.modelTestStopRequested = false;
    if (trackRun) {
      state.modelTestRun = {
        id: Date.now(), label: label, total: jobs.length, skipped: Number(opts.skipped || 0),
        results: {}, startedAt: Date.now(), finishedAt: 0, finished: false, stopped: false
      };
      jobs.forEach(function (job) { delete state.modelTestResults[modelTestKey(job.provider, job.model)]; });
    }
    setBusy(true);
    renderModels();
    updateControls();
    try {
      var intro = label + "：共 " + jobs.length + " 项，正在逐个测试…";
      if (opts.skipped) intro += "（已跳过 " + opts.skipped + " 个停用项）";
      showBanner("ok", intro, 0);
      for (var i = 0; i < jobs.length; i++) {
        if (state.modelTestStopRequested) break;
        var job = jobs[i];
        var key = modelTestKey(job.provider, job.model);
        var running = { running: true, provider: job.provider, model: job.model };
        state.modelTestResults[key] = running;
        runResults[key] = running;
        if (trackRun) state.modelTestRun.results[key] = running;
        renderModels();
        updateControls();
        var result;
        try {
          var resp = await mgmtFetch(MODELS_TEST_PATH, { method: "POST", body: JSON.stringify({ provider: job.provider, model: job.model }) });
          result = resp && typeof resp === "object" ? resp : { ok: false, provider: job.provider, model: job.model, error: "响应格式异常", failure_kind: "invalid_response" };
        } catch (err) {
          result = {
            ok: false,
            provider: job.provider,
            model: job.model,
            error: err && err.message ? err.message : "测试请求失败",
            failure_kind: "network"
          };
        }
        state.modelTestResults[key] = result;
        runResults[key] = result;
        if (trackRun) state.modelTestRun.results[key] = result;
        renderModels();
        updateControls();
        var progress = summarizeModelTestResults(runResults);
        showBanner("ok", label + "：进度 " + (i + 1) + "/" + jobs.length + "（通过 " + progress.passed + "，无法访问 " + progress.unavailable + "，其他失败 " + progress.failed + "）", 0);
      }
      if (trackRun) {
        state.modelTestRun.finished = true;
        state.modelTestRun.finishedAt = Date.now();
        state.modelTestRun.stopped = state.modelTestStopRequested;
      }
      var summary = summarizeModelTestResults(runResults);
      if (state.modelTestStopRequested) {
        showBanner("warn", label + "：已停止，已测试 " + summary.total + "/" + jobs.length + "（通过 " + summary.passed + "，无法访问 " + summary.unavailable + "，其他失败 " + summary.failed + "）");
      } else {
        showBanner(summary.unavailable || summary.failed ? "warn" : "ok", label + "：完成，通过 " + summary.passed + "，无法访问 " + summary.unavailable + "，其他失败 " + summary.failed);
      }
    } finally {
      state.modelTesting = false;
      state.modelTestStopRequested = false;
      setBusy(false);
      renderModels();
      updateControls();
    }
  }

  function runSingleModelTest(providerId, modelId) {
    return runModelTests([{ provider: providerId, model: modelId }], "测试 " + modelId, { trackRun: false });
  }

  function runSelectedModelTests() {
    var jobs = (state.modelSelected || []).map(modelKeyParts);
    if (!jobs.length) { showBanner("warn", "请先勾选要测试的模型"); return; }
    var eligible = eligibleTestJobs(jobs);
    if (!eligible.jobs.length) { showBanner("warn", "选中的模型均已停用，无法测试"); return; }
    return runModelTests(eligible.jobs, "测试选中模型", { trackRun: true, skipped: eligible.skipped });
  }

  function runProviderEnabledTests(providerId, models) {
    var meta = providerMeta(providerId);
    if (!providerEnabledInCfg(providerId)) { showBanner("warn", meta.name + " 已停用，无法测试"); return; }
    var source = models || filteredModelsForProvider(providerId);
    var jobs = source
      .filter(function (model) { return !modelDraftIsDisabled(providerId, model.id); })
      .map(function (model) { return { provider: providerId, model: model.id }; });
    if (!jobs.length) { showBanner("warn", meta.name + " 当前没有可测试的模型"); return; }
    return runModelTests(jobs, "测试 " + meta.name + " 当前可用模型", { trackRun: true, skipped: source.length - jobs.length });
  }

  function modelSelectionBlocked() {
    return !!(state.busy || state.saving || state.running || state.settingsSaving || state.modelsSaving || state.providerSaving || state.accountBusy || state.oauthBusy || state.modelTesting);
  }

  function refreshModelBatchActions() {
    var selected = selectedModelEntries();
    var selectedCount = selected.length;
    var providers = selectedProviderIds(selected);
    var blocked = modelSelectionBlocked();
    var enableBtn = $("btnEnableSelected");
    var disableBtn = $("btnDisableSelected");
    var keepBtn = $("btnKeepSelected");
    var testBtn = $("btnTestSelected");
    var stopBtn = $("btnStopModelTests");
    var unavailableBtn = $("btnDisableUnavailable");
    var clearBtn = $("btnClearModelSelection");
    var canEnable = selected.some(function (entry) { return modelDraftIsDisabled(entry.provider, entry.model.id); });
    var canDisable = selected.some(function (entry) { return !modelDraftIsDisabled(entry.provider, entry.model.id); });
    if (enableBtn) {
      enableBtn.textContent = "启用选中（" + selectedCount + "）";
      enableBtn.disabled = blocked || selectedCount === 0 || !canEnable;
      enableBtn.title = "启用所有已选模型（包括不在当前筛选结果中的已选项）";
    }
    if (disableBtn) {
      disableBtn.textContent = "停用选中（" + selectedCount + "）";
      disableBtn.disabled = blocked || selectedCount === 0 || !canDisable;
      disableBtn.title = "停用所有已选模型（包括不在当前筛选结果中的已选项）";
    }
    if (keepBtn) {
      if (!selectedCount) {
        keepBtn.textContent = "仅保留所选";
        keepBtn.disabled = true;
        keepBtn.title = "先选择同一厂商内要保留的模型";
      } else if (providers.length !== 1) {
        keepBtn.textContent = "仅保留所选（需单个厂商）";
        keepBtn.disabled = true;
        keepBtn.title = "仅保留所选只能在单个厂商内使用";
      } else {
        var providerId = providers[0];
        var meta = providerMeta(providerId);
        var models = selected.filter(function (entry) { return entry.provider === providerId; }).map(function (entry) { return entry.model; });
        var plan = keepOnlyPlan(providerId, models);
        var canKeep = plan.enableTargets.length + plan.disableOthers.length > 0;
        keepBtn.textContent = "仅保留 " + meta.name + " 所选（" + selectedCount + "）";
        keepBtn.disabled = blocked || !canKeep;
        keepBtn.title = canKeep ? "启用所选模型，并停用 " + meta.name + " 其他已启用模型" : meta.name + " 已经是该保留结果";
      }
    }
    if (testBtn) {
      testBtn.textContent = "测试选中（" + selectedCount + "）";
      testBtn.disabled = blocked || selectedCount === 0;
    }
    if (stopBtn) {
      stopBtn.hidden = !state.modelTesting;
      stopBtn.disabled = state.modelTestStopRequested;
      stopBtn.textContent = state.modelTestStopRequested ? "正在停止…" : "停止测试";
    }
    if (unavailableBtn) {
      var unavailable = unavailableModelsFromRun();
      unavailableBtn.hidden = unavailable.length === 0;
      unavailableBtn.textContent = "停用测试中无法访问的模型（" + unavailable.length + "）";
      unavailableBtn.disabled = blocked || unavailable.length === 0;
    }
    if (clearBtn) {
      clearBtn.hidden = selectedCount === 0;
      clearBtn.disabled = blocked || selectedCount === 0;
    }
  }

  function renderModelBatchBar(entries, scopeTotal) {
    var selectAll = $("modelSelectAll");
    var selectAllLabel = $("modelSelectAllLabel");
    var resultSummary = $("modelResultSummary");
    var selectionSummary = $("modelSelectionSummary");
    var selectedCount = (state.modelSelected || []).length;
    var visibleCount = entries.length;
    var visibleSelected = 0;
    entries.forEach(function (entry) { if (isModelSelected(entry.provider, entry.model.id)) visibleSelected++; });
    var hiddenSelected = Math.max(0, selectedCount - visibleSelected);
    if (selectAll) {
      selectAll.checked = visibleCount > 0 && visibleSelected === visibleCount;
      selectAll.indeterminate = visibleSelected > 0 && visibleSelected < visibleCount;
      selectAll.disabled = visibleCount === 0 || modelSelectionBlocked();
    }
    if (selectAllLabel) selectAllLabel.textContent = "全选当前结果（" + visibleCount + "）";
    if (resultSummary) resultSummary.textContent = "显示 " + visibleCount + " / " + scopeTotal;
    if (selectionSummary) {
      clear(selectionSummary);
      if (selectedCount) {
        selectionSummary.appendChild(document.createTextNode("已选 "));
        selectionSummary.appendChild(el("strong", { text: String(selectedCount) }));
        selectionSummary.appendChild(document.createTextNode(" 个模型"));
        if (hiddenSelected > 0) {
          selectionSummary.appendChild(document.createTextNode("（其中 " + hiddenSelected + " 个不在当前结果）"));
        }
      } else {
        selectionSummary.textContent = "尚未选择模型";
      }
    }
    refreshModelBatchActions();
  }

  function renderModelTestRunSummary() {
    var root = $("modelTestRunSummary");
    if (!root) return;
    var run = state.modelTestRun;
    if (!run) {
      root.hidden = true;
      clear(root);
      return;
    }
    root.hidden = false;
    clear(root);
    var summary = summarizeModelTestResults(run.results);
    var finishedCount = summary.passed + summary.unavailable + summary.failed;
    var title = run.finished ? (run.stopped ? "本次测试已停止" : "本次测试完成") : "正在测试";
    root.appendChild(el("strong", { text: title }));
    root.appendChild(el("span", { text: "已测试 " + finishedCount + " / " + run.total + " 个" }));
    root.appendChild(el("span", { class: "passed", text: "通过 " + summary.passed }));
    root.appendChild(el("span", { class: "unavailable", text: "无法访问 " + summary.unavailable }));
    root.appendChild(el("span", { class: "failed", text: "其他失败 " + summary.failed }));
    if (run.skipped) root.appendChild(el("span", { text: "已跳过 " + run.skipped + " 个停用项" }));
    if (run.finished && summary.unavailable > 0) root.appendChild(el("span", { text: "可一键停用确认无法访问的模型，其他失败不会计入。" }));
    if (run.stopped && finishedCount < run.total) root.appendChild(el("span", { text: "剩余 " + (run.total - finishedCount) + " 项未执行" }));
  }

  function renderModels() {
    if (!$("modelList")) return;
    var busyHint = $("modelBusyHint");
    if (busyHint) {
      busyHint.textContent = state.modelBusyLoading ? "正在查询繁忙度…" : (state.modelBusy && state.modelBusy.fetched_at ? "繁忙度更新于 " + fmtClock(state.modelBusy.fetched_at * 1000) : "");
    }
    var busyBtn = $("btnModelBusy");
    if (busyBtn) busyBtn.disabled = state.modelBusyLoading;
    syncModelFilterControls();
    renderModelFilters();
    renderModelStatusTabs();
    renderModelActiveFilters();
    var entries = visibleModelEntries();
    pruneModelSelection();
    renderModelBatchBar(entries, modelScopeTotal());
    renderModelTestRunSummary();
    var root = $("modelList");
    clear(root);
    var rendered = 0;
    PROVIDER_ORDER.forEach(function (providerId) {
      if (state.modelFilter !== "all" && state.modelFilter !== providerId) return;
      var meta = providerMeta(providerId);
      var allModels = providerCatalog(providerId).models || [];
      var models = filteredModelsForProvider(providerId);
      if (hasModelFilters() && !models.length) return;
      rendered++;
      var enabledCount = allModels.filter(function (model) { return !modelDraftIsDisabled(providerId, model.id); }).length;
      var enabledVisible = models.filter(function (model) { return !modelDraftIsDisabled(providerId, model.id); });
      var providerOn = providerEnabledInCfg(providerId);
      var groupSelected = 0;
      models.forEach(function (model) { if (isModelSelected(providerId, model.id)) groupSelected++; });
      var groupCheck = el("input", {
        type: "checkbox", class: "model-group-check",
        "aria-label": "选择 " + meta.name + " 当前结果（" + models.length + "）",
        title: "选择 " + meta.name + " 当前结果（" + models.length + "）"
      });
      groupCheck.checked = models.length > 0 && groupSelected === models.length;
      groupCheck.indeterminate = groupSelected > 0 && groupSelected < models.length;
      groupCheck.disabled = models.length === 0 || state.modelTesting || state.modelsSaving;
      groupCheck.dataset.modelSelectionCheck = "1";
      groupCheck.addEventListener("change", function () { setGroupVisibleSelected(providerId, groupCheck.checked); });
      var listNode = el("div", { class: "model-list" });
      if (!models.length) listNode.appendChild(el("div", { class: "empty", text: "该供应商暂无可用模型目录。" }));
      models.forEach(function (model) {
        var disabled = modelDraftIsDisabled(providerId, model.id);
        var reasons = modelDraftReasons(providerId, model.id);
        var badges = [];
        var ctx = fmtContext(model.context_length);
        if (ctx) badges.push(el("span", { class: "badge badge-none", text: ctx }));
        if (model.reasoning) badges.push(el("span", { class: "badge badge-none", text: "推理" }));
        if (model.supports_images) badges.push(el("span", { class: "badge badge-none", text: "图片" }));
        if (model.paid_variant_of) badges.push(el("span", { class: "badge badge-partial", text: "付费变体", title: "对应免费模型：" + model.paid_variant_of + "。免费额度用完后按积分使用，插件不会自动改道。" }));
        if (providerId === "workbuddy" && state.modelBusy && state.modelBusy.levels) {
          var bm = busyLevelMeta(state.modelBusy.levels[lower(model.id)]);
          if (bm) badges.push(el("span", { class: "badge " + bm.cls, text: "繁忙度·" + bm.text, title: "只读 /v2/chat/busy 观测，不参与选号或冷却" }));
        }
        reasons.forEach(function (reason) { badges.push(el("span", { class: "badge badge-partial", text: reason })); });
        var toggle = makeSwitch(!disabled, "启用或停用模型 " + model.id, function (checked) {
          setModelDisabled(providerId, model.id, !checked);
        });
        var selectionCheck = el("input", {
          type: "checkbox",
          checked: isModelSelected(providerId, model.id),
          disabled: state.modelTesting || state.modelsSaving,
          "aria-label": "选择 " + model.id + " 进行批量操作"
        });
        selectionCheck.dataset.modelSelectionCheck = "1";
        selectionCheck.addEventListener("change", function () { toggleModelSelection(providerId, model.id, selectionCheck.checked); });
        var soleEnabled = !disabled && enabledCount === 1;
        var keepBtn = el("button", {
          class: "btn btn-ghost btn-sm model-keep-btn", type: "button", disabled: state.modelTesting || state.modelsSaving || soleEnabled,
          dataset: { modelBulk: "1", actionDisabled: soleEnabled ? "1" : "0" },
          title: soleEnabled ? "已是该厂商唯一启用模型" : "仅保留此模型，停用 " + meta.name + " 其他已启用模型",
          "aria-label": soleEnabled ? model.id + " 已是该厂商唯一启用模型" : "仅保留模型 " + model.id,
          onclick: function () { keepSingleModel(providerId, model.id); }
        }, el("span", { text: soleEnabled ? "已是唯一" : "仅保留" }));
        var testBtn = el("button", {
          class: "btn btn-ghost btn-sm", type: "button", disabled: state.modelTesting || state.modelsSaving, dataset: { modelTest: "1" },
          "aria-label": "测试模型 " + model.id,
          onclick: function () { runSingleModelTest(providerId, model.id); }
        }, el("span", { text: "测试" }));
        var row = el("div", { class: "model-row" + (disabled ? " disabled" : "") },
          el("div", { class: "model-info" },
            selectionCheck,
            el("div", {},
              el("div", { class: "model-id", text: model.id }),
              model.name && lower(model.name) !== lower(model.id) ? el("div", { class: "model-name", text: model.name }) : null
            )
          ),
          el("div", { class: "model-badges" }, badges),
          el("div", { class: "model-toggle" }, toggle, el("span", { text: disabled ? "已停用" : "已启用" }), keepBtn, testBtn)
        );
        var testResult = state.modelTestResults[modelTestKey(providerId, model.id)];
        if (testResult) row.appendChild(modelTestResultNode(testResult));
        listNode.appendChild(row);
      });
      var hintText = enabledCount + " / " + allModels.length + " 已启用";
      if (hasModelFilters() && models.length !== allModels.length) hintText += " · 当前 " + models.length;
      var group = el("section", { class: "model-group" + (providerOn ? "" : " disabled") },
        el("div", { class: "model-group-head" },
          el("div", { class: "model-group-title" },
            groupCheck,
            el("img", { src: resourceURL(meta.logo), alt: "" }),
            el("strong", { text: meta.name }),
            el("span", { class: "badge " + (providerOn ? "badge-ok" : "badge-none"), text: providerOn ? "供应商已启用" : "供应商已停用" }),
            el("span", { class: "hint", text: hintText })
          ),
          el("div", { class: "model-group-actions" },
            el("button", {
              class: "btn btn-ghost btn-sm", type: "button", disabled: state.modelsSaving || state.modelTesting || !providerOn || !enabledVisible.length,
              dataset: { modelTest: "1", actionDisabled: (!providerOn || !enabledVisible.length) ? "1" : "0" },
              onclick: function () { runProviderEnabledTests(providerId, models); }
            }, el("span", { text: "测试当前可用（" + enabledVisible.length + "）" }))
          )
        ),
        listNode
      );
      root.appendChild(group);
    });
    if (!rendered) {
      var emptyNode = el("div", { class: "empty" });
      if (hasModelFilters()) {
        emptyNode.appendChild(el("div", { text: "当前筛选下没有匹配的模型。" }));
        emptyNode.appendChild(el("button", { class: "btn btn-secondary btn-sm", type: "button", text: "清除筛选", onclick: clearModelFilters }));
      } else {
        emptyNode.appendChild(el("div", { text: "暂无模型目录。" }));
      }
      root.appendChild(emptyNode);
    }
    updateControls();
  }

  // ---- provider settings ---------------------------------------------------

  function markSettingsDirty() {
    state.settingsDirty = true;
    var hint = $("settingsDirtyHint");
    if (hint) hint.hidden = false;
    var btn = $("btnReloadSettings");
    if (btn) btn.disabled = false;
  }

  function settingsField(labelText, input) {
    return el("div", { class: "field" }, el("label", { text: labelText }), input);
  }

  function settingsTextInput(value, placeholder, onInput) {
    var input = el("input", { type: "text", value: value === undefined || value === null ? "" : value, placeholder: placeholder || "", spellcheck: "false" });
    input.dataset.settingsField = "1";
    input.addEventListener("input", function () { onInput(input.value); markSettingsDirty(); });
    return input;
  }

  function settingsNumberInput(value, onInput) {
    var input = el("input", { type: "number", min: "1", max: "100", step: "1", value: value });
    input.dataset.settingsField = "1";
    input.addEventListener("input", function () { onInput(input.value); markSettingsDirty(); });
    return input;
  }

  function renderSettings() {
    if (!$("settingsForms")) return;
    var dirtyHint = $("settingsDirtyHint");
    if (dirtyHint) dirtyHint.hidden = !state.settingsDirty;
    var root = $("settingsForms");
    clear(root);
    if (!state.settingsDraft) return;
    var draft = state.settingsDraft;

    var siteSelect = el("select", {});
    [["workbuddy", "WorkBuddy（中国版）"], ["workbuddy-ai", "WorkBuddy AI（国际版）"]].forEach(function (pair) {
      siteSelect.appendChild(el("option", { value: pair[0], text: pair[1] }));
    });
    siteSelect.value = draft.workbuddy.site;
    siteSelect.dataset.settingsField = "1";
    siteSelect.addEventListener("change", function () { draft.workbuddy.site = siteSelect.value; markSettingsDirty(); });

    var prefixState = el("span", {
      text: draft.provider_model_prefix ? "已开启：例如 workbuddy-ai/glm-5.3 · WorkBuddy AI" : "已关闭：保留原始模型 ID 与名称"
    });
    var prefixSwitch = makeSwitch(draft.provider_model_prefix, "模型 ID 和名称带供应商标识", function (checked) {
      draft.provider_model_prefix = checked;
      prefixState.textContent = checked ? "已开启：例如 workbuddy-ai/glm-5.3 · WorkBuddy AI" : "已关闭：保留原始模型 ID 与名称";
      markSettingsDirty();
    });
    var namingCard = el("article", { class: "settings-card settings-card-wide" },
      el("div", { class: "settings-card-head" },
        el("div", {}, el("strong", { text: "模型标识" }), el("span", { text: "Codex 等客户端的模型选择器如何显示供应商" }))
      ),
      settingsField("模型 ID 与名称带供应商标识（provider_model_prefix）", el("div", { class: "switch-line" }, prefixSwitch, prefixState))
    );

    var wbCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("workbuddy.svg"), alt: "" }),
        el("div", {}, el("strong", { text: "WorkBuddy" }), el("span", { text: "中国版 / 国际版 OAuth 与请求标识" }))
      ),
      settingsField("默认登录版本（未指定入口时）", siteSelect),
      settingsField("每凭证最大并发", settingsNumberInput(draft.workbuddy.max_concurrency, function (v) { draft.workbuddy.max_concurrency = v; })),
      settingsField("桌面端版本（app_version）", settingsTextInput(draft.workbuddy.app_version, "5.9.3", function (v) { draft.workbuddy.app_version = v; })),
      settingsField("CLI 版本（cli_version）", settingsTextInput(draft.workbuddy.cli_version, "2.165.0", function (v) { draft.workbuddy.cli_version = v; }))
    );

    var snCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("sensenova.png"), alt: "" }),
        el("div", {}, el("strong", { text: "SenseNova" }), el("span", { text: "公测免费 API · API Key 凭证" }))
      ),
      settingsField("每凭证最大并发", settingsNumberInput(draft.sensenova.max_concurrency, function (v) { draft.sensenova.max_concurrency = v; })),
      settingsField("API Base URL", settingsTextInput(draft.sensenova.base_url, "https://token.sensenova.cn/v1", function (v) { draft.sensenova.base_url = v; }))
    );

    var msCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("modelscope.svg"), alt: "" }),
        el("div", {}, el("strong", { text: "ModelScope" }), el("span", { text: "API-Inference · Access Token 凭证" }))
      ),
      settingsField("每凭证最大并发", settingsNumberInput(draft.modelscope.max_concurrency, function (v) { draft.modelscope.max_concurrency = v; })),
      settingsField("API Base URL", settingsTextInput(draft.modelscope.base_url, "https://api-inference.modelscope.cn/v1", function (v) { draft.modelscope.base_url = v; }))
    );

    var ozCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("zen.png"), alt: "" }),
        el("div", {}, el("strong", { text: "OpenCode Zen Free" }), el("span", { text: "免密公共凭证 · OpenCode 2 请求身份" }))
      ),
      settingsField("每凭证最大并发", settingsNumberInput(draft.opencode_zen.max_concurrency, function (v) { draft.opencode_zen.max_concurrency = v; })),
      settingsField("最低 OpenCode 版本（opencode_version）", settingsTextInput(draft.opencode_zen.opencode_version, "2.2.5", function (v) { draft.opencode_zen.opencode_version = v; }))
    );

    var ogPlanSelect = el("select", {});
    [["auto", "自动识别"], ["go", "Go"], ["go-plus", "Go Plus"], ["go-teams", "Go Teams"]].forEach(function (pair) {
      ogPlanSelect.appendChild(el("option", { value: pair[0], text: pair[1] }));
    });
    ogPlanSelect.value = draft.opencode_go.plan;
    ogPlanSelect.dataset.settingsField = "1";
    ogPlanSelect.addEventListener("change", function () { draft.opencode_go.plan = ogPlanSelect.value; markSettingsDirty(); });
    var ogCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("opencode-go.png"), alt: "" }),
        el("div", {}, el("strong", { text: "OpenCode Go" }), el("span", { text: "Go 订阅 · 设备码 OAuth · 实时额度" }))
      ),
      settingsField("每凭证最大并发", settingsNumberInput(draft.opencode_go.max_concurrency, function (v) { draft.opencode_go.max_concurrency = v; })),
      settingsField("会话标识（session_id）", settingsTextInput(draft.opencode_go.session_id, "cpa-main", function (v) { draft.opencode_go.session_id = v; })),
      settingsField("User-Agent", settingsTextInput(draft.opencode_go.user_agent, "opencode/1.2.0", function (v) { draft.opencode_go.user_agent = v; })),
      settingsField("套餐标注（plan）", ogPlanSelect),
      settingsField("Inference Base URL", settingsTextInput(draft.opencode_go.base_url, "https://opencode.ai/inference/go", function (v) { draft.opencode_go.base_url = v; })),
      settingsField("Console URL", settingsTextInput(draft.opencode_go.console_url, "https://opencode.ai/console", function (v) { draft.opencode_go.console_url = v; }))
    );

    var mmRegionSelect = el("select", {});
    [["cn", "中国版（account.minimax.cn）"], ["global", "国际版（account.minimax.io）"]].forEach(function (pair) {
      mmRegionSelect.appendChild(el("option", { value: pair[0], text: pair[1] }));
    });
    mmRegionSelect.value = draft.minimax_code.region;
    mmRegionSelect.dataset.settingsField = "1";
    mmRegionSelect.addEventListener("change", function () { draft.minimax_code.region = mmRegionSelect.value; markSettingsDirty(); });
    var mmCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("minimax.png"), alt: "" }),
        el("div", {}, el("strong", { text: "MiniMax Code" }), el("span", { text: "设备码 OAuth · 中国版 / 国际版" }))
      ),
      settingsField("每凭证最大并发", settingsNumberInput(draft.minimax_code.max_concurrency, function (v) { draft.minimax_code.max_concurrency = v; })),
      settingsField("默认登录站点（未指定入口时）", mmRegionSelect),
      settingsField("Gateway Base URL（可选）", settingsTextInput(draft.minimax_code.base_url, "默认按站点选择", function (v) { draft.minimax_code.base_url = v; }))
    );

    var aiAssistantSwitch = makeSwitch(draft.aistudio2api.enable_assistant_models, "启用高风险 -build 助手模型", function (checked) {
      draft.aistudio2api.enable_assistant_models = checked;
      markSettingsDirty();
    });
    var aiCard = el("article", { class: "settings-card" },
      el("div", { class: "settings-card-head" },
        el("img", { src: resourceURL("aistudio.svg"), alt: "" }),
        el("div", {}, el("strong", { text: "Google AI Studio" }), el("span", { text: "本机浏览器 OAuth · 多账号" }))
      ),
      settingsField("数据目录（data_dir，默认 ~/.aistudio2api）", settingsTextInput(draft.aistudio2api.data_dir, "~/.aistudio2api", function (v) { draft.aistudio2api.data_dir = v; })),
      settingsField("默认代理（proxy，可选）", settingsTextInput(draft.aistudio2api.proxy, "http://127.0.0.1:7897", function (v) { draft.aistudio2api.proxy = v; })),
      settingsField("每账号最大并发", settingsNumberInput(draft.aistudio2api.per_account_concurrency, function (v) { draft.aistudio2api.per_account_concurrency = v; })),
      settingsField("最大活跃 WAA 工作线程", settingsNumberInput(draft.aistudio2api.max_active_workers, function (v) { draft.aistudio2api.max_active_workers = v; })),
      settingsField("-build 代码助手模型（高风险，默认关闭）", el("div", { class: "switch-line" }, aiAssistantSwitch, el("span", { text: "开启后公开 -build 模型；Google 可能限制频繁代码操作的账号" })))
    );

    root.appendChild(namingCard);
    var providerId = validProvider(state.selectedProvider) ? state.selectedProvider : "workbuddy";
    if (providerId === "workbuddy" || providerId === "workbuddy-ai") root.appendChild(wbCard);
    else if (providerId === "sensenova") root.appendChild(snCard);
    else if (providerId === "modelscope") root.appendChild(msCard);
    else if (providerId === "opencode-zen-free") root.appendChild(ozCard);
    else if (providerId === "opencode-go") root.appendChild(ogCard);
    else if (providerId === "minimax-code") root.appendChild(mmCard);
    else if (providerId === "aistudio2api") root.appendChild(aiCard);
  }

  async function saveSettings() {
    if (state.settingsSaving || !state.settingsDraft) return;
    var draft = state.settingsDraft;
    var wbMax = Number(draft.workbuddy.max_concurrency);
    var snMax = Number(draft.sensenova.max_concurrency);
    var msMax = Number(draft.modelscope.max_concurrency);
    var ozMax = Number(draft.opencode_zen.max_concurrency);
    var ogMax = Number(draft.opencode_go.max_concurrency);
    var mmMax = Number(draft.minimax_code.max_concurrency);
    var aiPerAccount = Number(draft.aistudio2api.per_account_concurrency);
    var aiMaxWorkers = Number(draft.aistudio2api.max_active_workers);
    if (!isFinite(wbMax) || wbMax < 1 || wbMax > 100 || Math.floor(wbMax) !== wbMax) {
      showBanner("err", "WorkBuddy 并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(snMax) || snMax < 1 || snMax > 100 || Math.floor(snMax) !== snMax) {
      showBanner("err", "SenseNova 并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(msMax) || msMax < 1 || msMax > 100 || Math.floor(msMax) !== msMax) {
      showBanner("err", "ModelScope 并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(ozMax) || ozMax < 1 || ozMax > 100 || Math.floor(ozMax) !== ozMax) {
      showBanner("err", "OpenCode Zen 并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(ogMax) || ogMax < 1 || ogMax > 100 || Math.floor(ogMax) !== ogMax) {
      showBanner("err", "OpenCode Go 并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(mmMax) || mmMax < 1 || mmMax > 100 || Math.floor(mmMax) !== mmMax) {
      showBanner("err", "MiniMax Code 并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(aiPerAccount) || aiPerAccount < 1 || aiPerAccount > 100 || Math.floor(aiPerAccount) !== aiPerAccount) {
      showBanner("err", "Google AI Studio 每账号并发数必须是 1–100 的整数"); return;
    }
    if (!isFinite(aiMaxWorkers) || aiMaxWorkers < 1 || aiMaxWorkers > 100 || Math.floor(aiMaxWorkers) !== aiMaxWorkers) {
      showBanner("err", "Google AI Studio 最大工作线程必须是 1–100 的整数"); return;
    }
    var appVersion = trim(draft.workbuddy.app_version);
    var cliVersion = trim(draft.workbuddy.cli_version);
    var opencodeVersion = trim(draft.opencode_zen.opencode_version);
    var openCodeGoSession = trim(draft.opencode_go.session_id);
    var openCodeGoUserAgent = trim(draft.opencode_go.user_agent);
    var openCodeGoBaseURL = trim(draft.opencode_go.base_url);
    var openCodeGoConsoleURL = trim(draft.opencode_go.console_url);
    var baseURL = trim(draft.sensenova.base_url);
    var msBaseURL = trim(draft.modelscope.base_url);
    var mmBaseURL = trim(draft.minimax_code.base_url);
    var aiProxy = trim(draft.aistudio2api.proxy);
    var aiDataDir = trim(draft.aistudio2api.data_dir);
    if (!appVersion || !cliVersion || !opencodeVersion) { showBanner("err", "版本字段不能为空"); return; }
    if (!openCodeGoSession || !openCodeGoUserAgent) { showBanner("err", "OpenCode Go 会话标识与 User-Agent 不能为空"); return; }
    if (!/^https?:\/\/[^/\s]+/i.test(baseURL)) { showBanner("err", "SenseNova Base URL 必须是 http(s) 地址"); return; }
    if (!/^https?:\/\/[^/\s]+/i.test(msBaseURL)) { showBanner("err", "ModelScope Base URL 必须是 http(s) 地址"); return; }
    if (!/^https:\/\/[^/\s]+/i.test(openCodeGoBaseURL)) { showBanner("err", "OpenCode Go Base URL 必须是 HTTPS 地址"); return; }
    if (!/^https:\/\/[^/\s]+/i.test(openCodeGoConsoleURL)) { showBanner("err", "OpenCode Go Console URL 必须是 HTTPS 地址"); return; }
    if (mmBaseURL && !/^https?:\/\/[^/\s]+/i.test(mmBaseURL)) { showBanner("err", "MiniMax Code Base URL 必须是 http(s) 地址"); return; }
    if (aiProxy && !/^(https?|socks5h?):\/\/[^/\s]+/i.test(aiProxy)) { showBanner("err", "Google AI Studio 代理必须是 http(s) 或 socks5 地址"); return; }
    state.settingsSaving = true;
    setBusy(true);
    try {
      showBanner("ok", "配置已保存，正在热重载插件…", 0);
      await patchPluginConfig({
        provider_model_prefix: draft.provider_model_prefix !== false,
        site: draft.workbuddy.site,
        max_concurrency: wbMax,
        app_version: appVersion,
        cli_version: cliVersion,
        sensenova: { max_concurrency: snMax, base_url: baseURL },
        modelscope: { max_concurrency: msMax, base_url: msBaseURL },
        opencode_zen: { max_concurrency: ozMax, opencode_version: opencodeVersion },
        opencode_go: {
          max_concurrency: ogMax,
          session_id: openCodeGoSession,
          user_agent: openCodeGoUserAgent,
          base_url: openCodeGoBaseURL,
          console_url: openCodeGoConsoleURL,
          plan: draft.opencode_go.plan
        },
        minimax_code: { max_concurrency: mmMax, region: draft.minimax_code.region, base_url: mmBaseURL },
        aistudio2api: {
          data_dir: aiDataDir,
          proxy: aiProxy,
          per_account_concurrency: aiPerAccount,
          max_active_workers: aiMaxWorkers,
          enable_assistant_models: !!draft.aistudio2api.enable_assistant_models
        }
      });
      state.settingsDirty = false;
      await delay(1200);
      await loadAll({ silent: false });
      showBanner("ok", "提供商配置已生效");
    } catch (err) {
      setBannerError(err);
      renderSettings();
    } finally {
      state.settingsSaving = false;
      setBusy(false);
    }
  }

  function reloadSettingsDraft() {
    if (state.settingsSaving) return;
    initSettingsDraft();
    renderSettings();
    updateControls();
    showBanner("ok", "已还原为当前已保存的配置");
  }

  // ---- WorkBuddy automation ------------------------------------------------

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
    state.running = true;
    setBusy(true);
    try {
      var resp = await mgmtFetch(MGMT + "/run", { method: "POST", body: JSON.stringify(filter || {}) });
      var results = (resp && resp.results) || [];
      var failed = resp && typeof resp.failed === "number" ? resp.failed : 0;
      showBanner(failed > 0 ? "warn" : "ok", summarizeOutcomes(results) + "，正在刷新状态…", 0);
      if (!hasDirtyState()) {
        await loadAll({ silent: true });
      } else {
        state.data = await mgmtFetch(MGMT);
        renderAll();
      }
      showBanner(failed > 0 ? "warn" : "ok", summarizeOutcomes(results));
    } catch (err) {
      setBannerError(err);
    } finally {
      state.running = false;
      setBusy(false);
    }
  }

  function makeSwitch(checked, ariaLabel, onChange) {
    var input = el("input", { type: "checkbox", "aria-label": ariaLabel, checked: !!checked });
    input.dataset.draftField = "1";
    input.addEventListener("change", function () { onChange(input.checked); });
    return el("label", { class: "switch" }, input, el("span", { class: "switch-track" }));
  }

  function updateControls() {
    var busy = state.busy || state.saving || state.running || state.settingsSaving || state.modelsSaving || state.providerSaving || state.accountBusy || state.oauthBusy || state.modelTesting;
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
    if (refreshBtn) refreshBtn.disabled = state.busy || state.saving || state.running || state.settingsSaving || state.modelsSaving || state.providerSaving || state.accountBusy || state.oauthBusy;
    var saveSettingsBtn = $("btnSaveSettings");
    if (saveSettingsBtn) saveSettingsBtn.disabled = busy || !state.settingsDirty || !state.settingsDraft;
    var reloadSettingsBtn = $("btnReloadSettings");
    if (reloadSettingsBtn) reloadSettingsBtn.disabled = busy || !state.settingsDirty;
    ["btnAddWorkbuddy", "btnAddWorkbuddyAI", "btnAddMiniMax", "btnAddMiniMaxGlobal", "btnAddAIStudio", "btnAddOpenCodeGo"].forEach(function (id) {
      var btn = $(id);
      if (btn) btn.disabled = busy || state.oauthBusy;
    });
    var buttons = document.querySelectorAll("[data-run-btn]");
    for (var i = 0; i < buttons.length; i++) buttons[i].disabled = busy || !state.data;
    var accountButtons = document.querySelectorAll("[data-account-btn]");
    for (var a = 0; a < accountButtons.length; a++) accountButtons[a].disabled = busy || state.accountBusy;
    var modelBulkButtons = document.querySelectorAll("[data-model-bulk]");
    for (var m = 0; m < modelBulkButtons.length; m++) modelBulkButtons[m].disabled = busy || state.modelsSaving || modelBulkButtons[m].dataset.actionDisabled === "1";
    var modelTestButtons = document.querySelectorAll("[data-model-test]");
    for (var t = 0; t < modelTestButtons.length; t++) modelTestButtons[t].disabled = busy || state.modelTesting || modelTestButtons[t].dataset.actionDisabled === "1";
    var modelSelectionChecks = document.querySelectorAll("[data-model-selection-check]");
    for (var k = 0; k < modelSelectionChecks.length; k++) modelSelectionChecks[k].disabled = busy;
    refreshModelBatchActions();
    var settingsFields = document.querySelectorAll("[data-settings-field]");
    for (var s = 0; s < settingsFields.length; s++) settingsFields[s].disabled = busy || state.settingsSaving;
    var switchInputs = document.querySelectorAll("[data-draft-field]");
    for (var j = 0; j < switchInputs.length; j++) switchInputs[j].disabled = busy || !state.data;
  }

  // ---- rendering -----------------------------------------------------------

  function renderAll() {
    syncRouteUI();
    renderTopPill();
    renderTabCounts();
    renderOverview();
    renderProviderNav();
    renderProviderDetail();
    renderAccountsTab();
    renderModels();
    renderSettings();
    renderMasterPill();
    renderAutomationStats();
    renderSchedulerControls();
    renderJobCards();
    renderAutomationAccounts();
    renderAutomationRuns();
    var hint = $("dirtyHint");
    if (hint) hint.hidden = !state.dirty;
    var updated = $("lastUpdated");
    if (updated) updated.textContent = state.lastUpdated ? "更新于 " + fmtClock(state.lastUpdated) : "";
    var last = $("lastRefresh");
    if (last) last.textContent = state.lastUpdated ? "更新于 " + fmtClock(state.lastUpdated) : "";
    updateControls();
  }

  function renderMasterPill() {
    var pill = $("autoMasterPill");
    if (!pill) return;
    if (!state.data) {
      pill.className = "pill pill-muted";
      pill.textContent = "正在读取";
      return;
    }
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

  function renderAutomationStats() {
    var root = $("statGrid");
    if (!root) return;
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
      { label: "调度状态", value: loopText, valueClass: "", sub: "时区 " + tz + (state.data.run_on_start ? " · 启动补跑开" : " · 启动补跑关") },
      { label: "下次运行", value: state.data.enabled ? earliestAutomationNextRun(tz) : "—", valueClass: "mono", sub: "距离下一次计划执行" },
      { label: "托管账号", value: String(accounts.length), valueClass: "mono", sub: accounts.length ? (enabled + " 个启用 · " + disabled + " 个停用") : "尚未检测到 WorkBuddy 凭证" },
      { label: "近期活动", value: latest, valueClass: "mono", sub: runs.length ? ("成功 " + counts.ok + " · 跳过 " + counts.skipped + " · 失败 " + (counts.failed + counts.partial)) : "尚无执行记录" }
    ];
    statItems.forEach(function (item) {
      root.appendChild(el("article", { class: "stat" },
        el("div", { class: "stat-label", text: item.label }),
        el("div", { class: "stat-value " + (item.valueClass || ""), text: item.value }),
        el("div", { class: "stat-sub", text: item.sub })
      ));
    });
  }

  function renderSchedulerControls() {
    var root = $("schedulerControls");
    if (!root) return;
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
    var tzControl = el("div", { class: "control" }, el("label", { text: "时区" }), tzInput);

    var delayInput = el("input", { type: "text", value: draft.account_delay, placeholder: "2s", spellcheck: "false" });
    delayInput.dataset.draftField = "1";
    delayInput.addEventListener("input", function () { draft.account_delay = delayInput.value; markDirty(); });
    var delayControl = el("div", { class: "control" }, el("label", { text: "账号间隔" }), delayInput);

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
    if (!root) return;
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
      if (lastRun) nextSub += " · 最近：" + statusMeta(lastRun.status).label + " " + fmtDate(lastRun.finished_at, state.data.timezone);

      var scheduleBox = el("div", { class: "job-schedule" }, previewNode, el("div", { class: "sub", text: nextSub }));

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
          el("div", { class: "field" }, el("label", { text: "每日时间（HH:MM，可逗号分隔）" }), atInput)
        );
      }

      var switchControl = makeSwitch(dj.enabled, "启用 " + jobTitle(job.id), function (checked) {
        dj.enabled = checked;
        stateLabel.textContent = checked ? "已启用" : "已停用";
        markDirty();
      });

      var runBtn = el("button", { class: "btn btn-primary btn-sm", type: "button", dataset: { runBtn: "1" } },
        el("span", { class: "btn-icon", text: "▶" }), el("span", { text: "立即运行" })
      );
      runBtn.addEventListener("click", function () { runJobs({ provider: "workbuddy", job: job.id }); });

      var card = el("article", { class: "job-card" },
        el("div", { class: "job-index", text: meta.index }),
        el("div", { class: "job-top" },
          el("div", {}, el("div", { class: "job-name", text: jobTitle(job.id) }), el("div", { class: "job-id", text: (job.id || "").toUpperCase() }))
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
    return el("div", {}, el("div", { class: "eyebrow", text: title }), list);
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
    if (Array.isArray(details.actions) && details.actions.length) body.appendChild(stringList("本轮动作", details.actions, "", "· "));
    if (Array.isArray(details.completed) && details.completed.length) body.appendChild(stringList("任务动作", details.completed, "", "· "));
    if (Array.isArray(details.failures) && details.failures.length) body.appendChild(stringList("失败项", details.failures, "err", "失败 · "));
    if (Array.isArray(details.warnings) && details.warnings.length) body.appendChild(stringList("提示", details.warnings, "warn", "提示 · "));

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

  function renderAutomationAccounts() {
    var root = $("accountList");
    if (!root) return;
    clear(root);
    if (!state.data) return;
    var tz = state.data.timezone || "Asia/Shanghai";
    var accounts = (state.data.accounts || []).filter(function (a) { return a.provider === "workbuddy"; });
    var hint = $("accountHint");
    if (hint) hint.textContent = accounts.length ? (accounts.length + " 个账号 · 支持单账号/单任务手动运行") : "";
    if (!accounts.length) {
      root.appendChild(el("div", { class: "empty", text: "尚未检测到 WorkBuddy 凭证。请先在「供应商 > WorkBuddy」中添加账号。" }));
      return;
    }
    var jobs = providerJobs("workbuddy");
    accounts.forEach(function (account) {
      var accountFilter = account.auth_id || account.label || account.name || "";
      var runAccountBtn = el("button", { class: "btn btn-ghost btn-sm", type: "button", dataset: { runBtn: "1" } },
        el("span", { class: "btn-icon", text: "▶" }), el("span", { text: "运行全部" })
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
        runOne.addEventListener("click", function () { runJobs({ provider: "workbuddy", job: job.id, account: accountFilter }); });
        var metaText = item.schedule || "";
        if (item.next_run) metaText += (metaText ? " · " : "") + "下次 " + fmtDate(item.next_run, tz);
        var summaryText = last ? (last.summary || last.error || statusMeta(last.status).label) : "尚无执行记录";
        var timeText = last
          ? ("执行于 " + fmtDate(last.finished_at || last.started_at, tz) + (last.attempts ? " · 尝试 " + last.attempts + " 次" : ""))
          : "等待首次调度";
        var mainRow = el("div", { class: "job-row-main" },
          el("div", {}, el("div", { class: "row-job-title", text: jobTitle(job.id) }), el("div", { class: "row-job-meta", text: metaText })),
          statusBadge(last && last.status),
          el("div", { class: "row-summary" }, el("div", { text: summaryText }), el("div", { class: "row-time", text: timeText })),
          el("div", { class: "row-actions" }, runOne)
        );
        var row = el("div", { class: "job-row" }, mainRow);
        var detailsNode = renderDetails(last, job.id);
        if (detailsNode) {
          var pendingCount = last && last.details && Array.isArray(last.details.pending) ? last.details.pending.length : 0;
          var summaryLabel = "查看详情" + (pendingCount ? " · 待办 " + pendingCount : "");
          row.appendChild(el("details", { class: "row-details" }, el("summary", { text: summaryLabel }), detailsNode));
        }
        jobsBox.appendChild(row);
      });
      root.appendChild(el("article", { class: "account-card" + (account.disabled ? " disabled" : "") }, header, jobsBox));
    });
  }

  function renderAutomationRuns() {
    var body = $("runTableBody");
    if (!body) return;
    clear(body);
    if (!state.data) return;
    var tz = state.data.timezone || "Asia/Shanghai";
    var runs = state.data.last_runs || [];
    var filter = state.runResultFilter || "all";
    if (filter !== "all") {
      runs = runs.filter(function (rec) { return rec.status === filter; });
    }
    if (!runs.length) {
      var emptyText = filter === "all" ? "暂无执行记录，点击上方“运行全部任务”开始第一轮。" : "当前结果筛选下没有执行记录。";
      body.appendChild(el("tr", {}, el("td", { colspan: "6", class: "empty", text: emptyText })));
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
    state.signedOut = false;
    state.key = key;
    state.connError = "";
    rememberSessionKey(key);
    if (input) input.value = "";
    var ok = await loadAll({ silent: false });
    if (ok) showBanner("ok", "已连接到 CPA 管理接口");
  }

  function bindEvents() {
    var keyForm = $("keyForm");
    if (keyForm) keyForm.addEventListener("submit", submitKey);
    var keyToggle = $("keyToggle");
    if (keyToggle) {
      keyToggle.addEventListener("click", function () {
        var input = $("keyInput");
        if (!input) return;
        var show = input.type === "password";
        input.type = show ? "text" : "password";
        keyToggle.setAttribute("aria-pressed", show ? "true" : "false");
        keyToggle.setAttribute("aria-label", show ? "隐藏管理密钥" : "显示管理密钥");
        input.focus();
      });
    }

    var logout = $("btnLogout");
    if (logout) {
      logout.addEventListener("click", async function () {
        if (hasDirtyState()) {
          var discard = await confirmAction("退出当前会话", "当前有未保存的修改，退出后将丢失。确定继续吗？", "退出会话");
          if (!discard) return;
        }
        cancelOAuthFlow(true);
        state.requestSeq++;
        state.signedOut = true;
        state.key = "";
        state.connError = "";
        state.cfg = null;
        state.autoCfg = null;
        state.data = null;
        state.credentials = [];
        state.modelCatalog = [];
        state.dirty = false;
        state.settingsDirty = false;
        state.draft = null;
        state.settingsDraft = null;
        state.modelDraft = null;
        state.modelSelected = [];
        state.modelTestResults = {};
        state.modelTestRun = null;
        state.modelUndo = null;
        state.modelTesting = false;
        state.modelTestStopRequested = false;
        forgetSessionKey();
        showGate();
        showToast("ok", "已清除当前页面的管理密钥");
      });
    }

    var sidebarNav = $("sidebarNav");
    if (sidebarNav) {
      sidebarNav.addEventListener("click", function (event) {
        var btn = event.target && event.target.closest ? event.target.closest("[data-view-link]") : null;
        if (btn) navigateView(btn.dataset.viewLink);
      });
    }
    var openers = document.querySelectorAll("[data-open-view]");
    for (var o = 0; o < openers.length; o++) {
      openers[o].addEventListener("click", function (event) {
        if (event.currentTarget && event.currentTarget.dataset.openView) navigateView(event.currentTarget.dataset.openView);
      });
    }

    window.addEventListener("hashchange", function () {
      var route = parseHash(location.hash);
      applyRoute(route);
      var canonical = hashForRoute(routeFromState());
      if (location.hash !== canonical) {
        try { history.replaceState(null, "", canonical); } catch (e) { /* ignore */ }
      }
    });
    window.addEventListener("beforeunload", function (event) {
      if (!hasDirtyState()) return;
      event.preventDefault();
      event.returnValue = "";
    });

    var refreshBtn = $("btnRefresh");
    if (refreshBtn) {
      refreshBtn.addEventListener("click", async function () {
        if (hasDirtyState()) {
          var discard = await confirmAction("刷新并丢弃修改", "当前有未保存的配置、模型或调度修改，确定刷新并丢弃吗？", "刷新并丢弃");
          if (!discard) return;
        }
        state.dirty = false;
        state.settingsDirty = false;
        state.modelSelected = [];
        state.modelUndo = null;
        var ok = await loadAll({ silent: false });
        if (ok) showBanner("ok", "状态已刷新");
      });
    }

    var btnModelBusy = $("btnModelBusy");
    if (btnModelBusy) btnModelBusy.addEventListener("click", function () { queryModelBusy(true); });
    var btnObsRefresh = $("btnRefreshObservability");
    if (btnObsRefresh) btnObsRefresh.addEventListener("click", function () { refreshObservability(false); });

    var providerTabs = $("providerTabs");
    if (providerTabs) {
      providerTabs.addEventListener("click", function (event) {
        var btn = event.target && event.target.closest ? event.target.closest("[data-provider-tab]") : null;
        if (btn) navigateRoute({ view: "providers", provider: state.selectedProvider, providerTab: btn.dataset.providerTab });
      });
    }

    var automationTabs = $("automationTabs");
    if (automationTabs) {
      automationTabs.addEventListener("click", function (event) {
        var btn = event.target && event.target.closest ? event.target.closest("[data-automation-tab]") : null;
        if (btn) navigateRoute({ view: "automation", automationTab: btn.dataset.automationTab });
      });
    }

    var addWorkbuddy = $("btnAddWorkbuddy");
    if (addWorkbuddy) addWorkbuddy.addEventListener("click", function () { startOAuth("workbuddy"); });
    var addWorkbuddyAI = $("btnAddWorkbuddyAI");
    if (addWorkbuddyAI) addWorkbuddyAI.addEventListener("click", function () { startOAuth("workbuddy-ai"); });
    var addMiniMax = $("btnAddMiniMax");
    if (addMiniMax) addMiniMax.addEventListener("click", function () { startOAuth("minimax-code"); });
    var addMiniMaxGlobal = $("btnAddMiniMaxGlobal");
    if (addMiniMaxGlobal) addMiniMaxGlobal.addEventListener("click", function () { startOAuth("minimax-code-global"); });
    var addAIStudio = $("btnAddAIStudio");
    if (addAIStudio) addAIStudio.addEventListener("click", function () { startOAuth("aistudio2api"); });
    var addOpenCodeGo = $("btnAddOpenCodeGo");
    if (addOpenCodeGo) addOpenCodeGo.addEventListener("click", function () { startOAuth("opencode-go"); });
    var oauthCancel = $("oauthFlowCancel");
    if (oauthCancel) oauthCancel.addEventListener("click", function () {
      cancelOAuthFlow(false);
      showBanner("ok", "已取消登录");
    });

    var senseForm = $("senseNovaKeyForm");
    if (senseForm) senseForm.addEventListener("submit", submitSenseNovaKey);
    var modelScopeForm = $("modelScopeTokenForm");
    if (modelScopeForm) modelScopeForm.addEventListener("submit", submitModelScopeToken);
    var openCodeGoForm = $("openCodeGoKeyForm");
    if (openCodeGoForm) openCodeGoForm.addEventListener("submit", submitOpenCodeGoKey);
    var senseShow = $("btnShowSenseForm");
    if (senseShow) {
      senseShow.addEventListener("click", function () {
        var panel = $("senseNovaKeyPanel");
        if (!panel) return;
        panel.hidden = !panel.hidden;
        if (panel.hidden && $("senseKey")) $("senseKey").value = "";
        senseShow.setAttribute("aria-expanded", panel.hidden ? "false" : "true");
        if (!panel.hidden && $("senseKey")) $("senseKey").focus();
      });
    }
    var modelScopeShow = $("btnShowModelScopeForm");
    if (modelScopeShow) {
      modelScopeShow.addEventListener("click", function () {
        var panel = $("modelScopeTokenPanel");
        if (!panel) return;
        panel.hidden = !panel.hidden;
        if (panel.hidden && $("modelScopeToken")) $("modelScopeToken").value = "";
        modelScopeShow.setAttribute("aria-expanded", panel.hidden ? "false" : "true");
        if (!panel.hidden && $("modelScopeToken")) $("modelScopeToken").focus();
      });
    }
    var openCodeGoShow = $("btnShowOpenCodeGoKeyForm");
    if (openCodeGoShow) {
      openCodeGoShow.addEventListener("click", function () {
        var panel = $("openCodeGoKeyPanel");
        if (!panel) return;
        panel.hidden = !panel.hidden;
        if (panel.hidden && $("openCodeGoKey")) $("openCodeGoKey").value = "";
        openCodeGoShow.setAttribute("aria-expanded", panel.hidden ? "false" : "true");
        if (!panel.hidden && $("openCodeGoKey")) $("openCodeGoKey").focus();
      });
    }
    var closeForms = document.querySelectorAll("[data-close-credential-form]");
    for (var c = 0; c < closeForms.length; c++) {
      closeForms[c].addEventListener("click", function (event) {
        var panelId = event.currentTarget.dataset.closeCredentialForm;
        var panel = $(panelId);
        if (panel) panel.hidden = true;
        if (panelId === "senseNovaKeyPanel" && $("senseKey")) $("senseKey").value = "";
        if (panelId === "modelScopeTokenPanel" && $("modelScopeToken")) $("modelScopeToken").value = "";
        if (panelId === "openCodeGoKeyPanel" && $("openCodeGoKey")) $("openCodeGoKey").value = "";
        if (panelId === "senseNovaKeyPanel" && $("btnShowSenseForm")) $("btnShowSenseForm").setAttribute("aria-expanded", "false");
        if (panelId === "modelScopeTokenPanel" && $("btnShowModelScopeForm")) $("btnShowModelScopeForm").setAttribute("aria-expanded", "false");
        if (panelId === "openCodeGoKeyPanel" && $("btnShowOpenCodeGoKeyForm")) $("btnShowOpenCodeGoKeyForm").setAttribute("aria-expanded", "false");
      });
    }

    var modelSearch = $("modelSearch");
    if (modelSearch) {
      modelSearch.addEventListener("input", function () {
        state.modelSearch = modelSearch.value;
        applyModelFilterChange();
      });
    }
    var advancedBtn = $("btnModelAdvanced");
    if (advancedBtn) {
      advancedBtn.addEventListener("click", function () {
        state.modelAdvancedOpen = !state.modelAdvancedOpen;
        renderModels();
      });
    }
    var advancedPanel = $("modelAdvancedPanel");
    if (advancedPanel) {
      advancedPanel.addEventListener("keydown", function (event) {
        if (event.key !== "Escape" || !state.modelAdvancedOpen) return;
        state.modelAdvancedOpen = false;
        renderModels();
        if (advancedBtn) advancedBtn.focus();
      });
    }
    var clearFiltersBtn = $("btnClearModelFilters");
    if (clearFiltersBtn) clearFiltersBtn.addEventListener("click", clearModelFilters);
    var capReasoning = $("modelCapReasoning");
    if (capReasoning) {
      capReasoning.addEventListener("change", function () {
        state.modelCapabilities.reasoning = !!capReasoning.checked;
        applyModelFilterChange();
      });
    }
    var capImages = $("modelCapImages");
    if (capImages) {
      capImages.addEventListener("change", function () {
        state.modelCapabilities.images = !!capImages.checked;
        applyModelFilterChange();
      });
    }
    var contextFilter = $("modelContextFilter");
    if (contextFilter) {
      contextFilter.addEventListener("change", function () {
        state.modelContext = contextFilter.value;
        applyModelFilterChange();
      });
    }
    var disabledReasonFilter = $("modelDisabledReasonFilter");
    if (disabledReasonFilter) {
      disabledReasonFilter.addEventListener("change", function () {
        state.modelDisabledReason = disabledReasonFilter.value;
        if (state.modelDisabledReason !== "any") state.modelStatus = "disabled";
        applyModelFilterChange();
      });
    }
    var testFilter = $("modelTestFilter");
    if (testFilter) {
      testFilter.addEventListener("change", function () {
        state.modelTestFilter = testFilter.value;
        applyModelFilterChange();
      });
    }
    var selectAllModels = $("modelSelectAll");
    if (selectAllModels) {
      selectAllModels.addEventListener("change", function () {
        setAllVisibleSelected(!!selectAllModels.checked);
      });
    }
    var keepSelectedBtn = $("btnKeepSelected");
    if (keepSelectedBtn) keepSelectedBtn.addEventListener("click", keepSelectedModels);
    var disableSelectedBtn = $("btnDisableSelected");
    if (disableSelectedBtn) disableSelectedBtn.addEventListener("click", disableSelectedModels);
    var enableSelectedBtn = $("btnEnableSelected");
    if (enableSelectedBtn) enableSelectedBtn.addEventListener("click", enableSelectedModels);
    var testSelectedBtn = $("btnTestSelected");
    if (testSelectedBtn) testSelectedBtn.addEventListener("click", function () { runSelectedModelTests(); });
    var stopModelTestsBtn = $("btnStopModelTests");
    if (stopModelTestsBtn) {
      stopModelTestsBtn.addEventListener("click", function () {
        if (!state.modelTesting) return;
        state.modelTestStopRequested = true;
        renderModels();
        updateControls();
      });
    }
    var disableUnavailableBtn = $("btnDisableUnavailable");
    if (disableUnavailableBtn) disableUnavailableBtn.addEventListener("click", disableUnavailableFromRun);
    var clearModelSelectionBtn = $("btnClearModelSelection");
    if (clearModelSelectionBtn) clearModelSelectionBtn.addEventListener("click", clearModelSelection);

    var saveSettingsBtn = $("btnSaveSettings");
    if (saveSettingsBtn) saveSettingsBtn.addEventListener("click", function () { saveSettings(); });
    var reloadSettingsBtn = $("btnReloadSettings");
    if (reloadSettingsBtn) reloadSettingsBtn.addEventListener("click", reloadSettingsDraft);

    var runAllBtn = $("btnRunAll");
    if (runAllBtn) runAllBtn.addEventListener("click", function () { runJobs({ provider: "workbuddy" }); });
    var runFilter = $("runResultFilter");
    if (runFilter) {
      runFilter.addEventListener("change", function () {
        state.runResultFilter = runFilter.value;
        renderAutomationRuns();
      });
    }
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
    initTheme();
    bindEvents();
    var initialRoute = parseHash(location.hash);
    applyRoute(initialRoute);
    var normalized = hashForRoute(initialRoute);
    if (location.hash !== normalized) {
      try { history.replaceState(null, "", normalized); } catch (e) { /* ignore */ }
    }
    var initial = sessionKey() || panelAuthKey();
    if (initial) {
      state.signedOut = false;
      state.key = initial;
      var ok = await loadAll({ silent: false });
      if (!ok && !state.connError) showGate("无法读取控制台状态，请检查 CPA 服务与管理密钥");
    } else {
      showGate();
    }
    state.refreshTimer = setInterval(function () {
      if (document.hidden) return;
      if (!activeKey() || !state.cfg) return;
      if (state.busy || state.running || state.saving || state.settingsSaving || state.modelsSaving || state.providerSaving || state.accountBusy || state.oauthBusy) return;
      if (hasDirtyState()) return;
      loadAll({ silent: true });
    }, 20000);
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
