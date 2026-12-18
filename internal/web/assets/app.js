(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  var state = {
    keyword: "",
    status: "",
    mediaType: "",
    sort: "title_asc",
    offset: 0,
    limit: 60,
    loaded: [],
    total: 0,
    hasMore: false,
    busy: false
  };

  var STATUS_LABEL = {
    ok: "已完成",
    miss: "待刮削",
    doubt: "存疑",
    updating: "追更中",
    incomplete: "集数异常",
    manual: "手动完成"
  };

  var STATUS_HINT = {
    ok: "元数据已齐全",
    miss: "还没有完成刮削",
    doubt: "自动匹配结果存疑，建议人工核对或重新匹配",
    updating: "本地集数落后于 TMDB，继续追加新集会自动补刮",
    incomplete: "本地集数多于 TMDB 或季信息不一致，请检查文件命名",
    manual: "已手动标记完成，不再自动刮削"
  };

  var lastPill = "";

  function esc(v) {
    if (v === null || v === undefined) return "";
    return String(v)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function api(method, url, body) {
    var opt = { method: method, headers: {} };
    if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    return fetch(url, opt).then(function (res) {
      return res.json().catch(function () { return {}; }).then(function (data) {
        if (!res.ok) {
          var msg = (data && data.error) ? data.error : ("请求失败（HTTP " + res.status + "）");
          throw new Error(msg);
        }
        return data;
      });
    });
  }

  var toastTimer = null;
  function toast(msg, kind) {
    var el = $("toast");
    el.textContent = msg;
    el.className = "toast " + (kind || "ok");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      el.className = "toast hidden";
    }, 3600);
  }

  /* ---------------- 状态轮询 ---------------- */

  function renderPill(p) {
    var busy = p.scanning || p.scraping || (p.queue_len || 0) > 0;
    var pillEl = $("statusPill");
    var text, cls;
    if (busy) {
      if (p.scanning) {
        text = "扫描中";
      } else if (p.current) {
        text = "刮削中 · " + p.current;
      } else {
        text = "处理中（队列 " + (p.queue_len || 0) + "）";
      }
      cls = "pill busy";
    } else if (p.last_scan_error) {
      text = "空闲 · 上次扫描异常";
      cls = "pill err";
    } else {
      text = "空闲";
      cls = "pill";
    }
    var sig = cls + "|" + text + "|" + (state.dryRun ? "1" : "0");
    if (sig !== lastPill) {
      lastPill = sig;
      pillEl.className = cls;
      pillEl.innerHTML = '<i class="dot"></i><span>' + esc(text) + "</span>" +
        (state.dryRun ? ' <em class="pill-tag">DRY-RUN</em>' : "");
    }
  }

  function renderProgress(p) {
    var bar = $("progressBar");
    var busy = p.scanning || p.scraping || (p.queue_len || 0) > 0;
    if (!busy) {
      bar.classList.add("hidden");
      return;
    }
    var parts = [];
    if (p.scanning) parts.push("正在扫描媒体目录…");
    if (p.current) parts.push("刮削：" + p.current);
    if ((p.queue_len || 0) > 0) parts.push("队列剩余 " + p.queue_len);
    if (p.last_message) parts.push(p.last_message);
    $("progressText").textContent = parts.join(" · ");
    bar.classList.remove("hidden");
  }

  function renderStats(stats) {
    var cards = [
      { key: "", label: "全部", value: stats.total, cls: "all" },
      { key: "ok", label: "已完成", value: stats.ok, cls: "ok" },
      { key: "miss", label: "待刮削", value: stats.miss, cls: "miss" },
      { key: "doubt", label: "存疑", value: stats.doubt, cls: "doubt" },
      { key: "updating", label: "追更中", value: stats.updating, cls: "updating" },
      { key: "incomplete", label: "集数异常", value: stats.incomplete, cls: "incomplete" },
      { key: "manual", label: "手动完成", value: stats.manual, cls: "manual" }
    ];
    var html = "";
    for (var i = 0; i < cards.length; i++) {
      var c = cards[i];
      var active = state.status === c.key ? " active" : "";
      html += '<button class="stat ' + c.cls + active + '" data-status="' + esc(c.key) + '" title="' +
        esc(STATUS_HINT[c.key] || "查看全部作品") + '">' +
        '<span class="num">' + esc(c.value || 0) + "</span>" +
        '<span class="lbl">' + esc(c.label) + "</span></button>";
    }
    $("stats").innerHTML = html;
  }

  var lastStatusSig = "";
  var reloadTimer = null;

  function pollStatus() {
    api("GET", "/api/status").then(function (d) {
      state.dryRun = !!d.dry_run;
      $("rootPath").textContent = d.root || "";
      var ver = d.version || "dev";
      if (ver === "dev") {
        $("appVersion").textContent = "";
      } else if (/^\d/.test(ver)) {
        $("appVersion").textContent = "v" + ver;
      } else {
        $("appVersion").textContent = ver;
      }
      renderPill(d.progress || {});
      renderProgress(d.progress || {});
      renderStats(d.stats || {});

      var p = d.progress || {};
      var sig = JSON.stringify([
        d.stats,
        p.scanning, p.scraping, p.queue_len,
        p.scraped_ok, p.scraped_failed,
        p.last_scan_at, p.last_scan_error || ""
      ]);
      if (sig !== lastStatusSig) {
        var first = lastStatusSig === "";
        lastStatusSig = sig;
        if (!first) {
          clearTimeout(reloadTimer);
          reloadTimer = setTimeout(function () { loadItems(false); }, 400);
        }
      }
      if ($("logsBox").open) loadLogs();
    }).catch(function (err) {
      var pillEl = $("statusPill");
      pillEl.className = "pill err";
      pillEl.innerHTML = '<i class="dot"></i><span>连接中断</span>';
      $("rootPath").textContent = "无法连接后端服务：" + err.message;
    });
  }

  /* ---------------- 列表 ---------------- */

  function statusBadge(status) {
    var label = STATUS_LABEL[status] || status || "未知";
    return '<span class="badge ' + esc(status) + '">' + esc(label) + "</span>";
  }

  function typeTag(mt) {
    if (mt === "tv") return '<span class="type-tag tv">剧集</span>';
    if (mt === "movie") return '<span class="type-tag movie">电影</span>';
    return "";
  }

  function detailLine(it) {
    if (it.media_type === "tv") {
      var parts = [];
      if (it.ep_local) parts.push("本地 " + it.ep_local + " 集");
      if (it.ep_tmdb) parts.push("TMDB " + it.ep_tmdb + " 集");
      if (it.ep_scraped) parts.push("已刮 " + it.ep_scraped + " 集");
      if (parts.length) return parts.join(" · ");
    }
    return "";
  }

  function cardHTML(it) {
    var title = it.title || "未命名";
    var img = it.poster_url
      ? '<img src="' + esc(it.poster_url) + '" alt="" loading="lazy" onerror="this.remove()">'
      : "";
    var meta = [];
    if (it.year) meta.push('<span class="year">(' + esc(it.year) + ")</span>");
    if (it.tmdb_id) meta.push("<span>TMDB " + esc(it.tmdb_id) + "</span>");
    if (it.file_count > 1) meta.push("<span>" + it.file_count + " 个 .strm</span>");

    var detail = detailLine(it);
    var err = it.last_error
      ? '<div class="error-line" title="' + esc(it.last_error) + '">' + esc(truncate(it.last_error, 120)) + "</div>"
      : "";

    var manualBtn = it.manual_done
      ? '<button class="mini" data-act="manual" data-done="0">恢复自动</button>'
      : '<button class="mini" data-act="manual" data-done="1">标为完成</button>';

    var rematchLabel = (it.status === "doubt" || it.status === "incomplete" || it.status === "miss")
      ? "手动匹配" : "重新匹配";

    return '<article class="card" data-key="' + esc(it.key) + '">' +
      '<div class="poster' + (it.poster_url ? "" : " noimg") + '" data-letter="' + esc(title.charAt(0)) + '">' + img +
      statusBadge(it.status) + typeTag(it.media_type) + "</div>" +
      '<div class="card-body">' +
      '<h3 class="title" title="' + esc(title) + '">' + esc(title) + "</h3>" +
      '<div class="meta">' + meta.join("") + "</div>" +
      (detail ? '<div class="meta detail">' + esc(detail) + "</div>" : "") +
      '<div class="folder" title="' + esc(it.folder) + '">' + esc(it.folder) + "</div>" +
      err +
      '<div class="actions">' +
      '<button class="mini primary" data-act="rescrape">重新刮削</button>' +
      '<button class="mini" data-act="rematch">' + rematchLabel + "</button>" +
      manualBtn +
      '<button class="mini danger" data-act="clear">清除</button>' +
      "</div></div></article>";
  }

  function truncate(s, n) {
    s = String(s || "");
    return s.length > n ? s.slice(0, n) + "…" : s;
  }

  function renderItems(append) {
    var grid = $("grid");
    if (!append) grid.innerHTML = "";
    if (!state.loaded.length) {
      $("empty").classList.remove("hidden");
      $("btnMore").classList.add("hidden");
      if (state.keyword || state.status || state.mediaType) {
        $("emptyText").textContent = "没有符合筛选条件的作品。";
      } else {
        $("emptyText").textContent = "还没有作品。把整理好的 .strm 影视目录放进媒体根目录，程序会自动发现并刮削。";
      }
      return;
    }
    $("empty").classList.add("hidden");
    var html = "";
    for (var i = 0; i < state.loaded.length; i++) html += cardHTML(state.loaded[i]);
    grid.innerHTML = html;
    $("btnMore").classList.toggle("hidden", !state.hasMore);
    $("btnMore").textContent = "加载更多（已显示 " + state.loaded.length + " / " + state.total + "）";
  }

  function loadItems(append) {
    if (state.busy) return Promise.resolve();
    state.busy = true;
    var q = new URLSearchParams();
    if (state.keyword) q.set("q", state.keyword);
    if (state.status) q.set("status", state.status);
    if (state.mediaType) q.set("media_type", state.mediaType);
    if (state.sort) q.set("sort", state.sort);
    q.set("limit", String(state.limit));
    q.set("offset", String(append ? state.loaded.length : 0));
    return api("GET", "/api/items?" + q.toString()).then(function (d) {
      var items = d.items || [];
      if (append) {
        state.loaded = state.loaded.concat(items);
      } else {
        state.loaded = items;
      }
      state.total = d.total || 0;
      state.hasMore = !!d.has_more;
      renderItems(append);
      if (d.stats) renderStats(d.stats);
    }).catch(function (err) {
      toast("加载列表失败：" + err.message, "error");
    }).then(function () {
      state.busy = false;
    });
  }

  /* ---------------- 日志 ---------------- */

  function loadLogs() {
    api("GET", "/api/logs?limit=200").then(function (d) {
      var lines = d.lines || [];
      if (!lines.length) {
        $("logView").textContent = "暂无日志。";
        return;
      }
      var html = "";
      for (var i = 0; i < lines.length; i++) {
        var ln = lines[i];
        var lv = String(ln.level || "info").toLowerCase();
        html += '<span class="lv-' + esc(lv) + '">' +
          esc(ln.time) + "  " + esc(lv.toUpperCase()) + "  " + esc(ln.msg) + "\n</span>";
      }
      var el = $("logView");
      el.innerHTML = html;
      el.scrollTop = el.scrollHeight;
    }).catch(function () { /* 忽略日志加载失败 */ });
  }

  /* ---------------- 操作 ---------------- */

  function findItem(key) {
    for (var i = 0; i < state.loaded.length; i++) {
      if (state.loaded[i].key === key) return state.loaded[i];
    }
    return null;
  }

  function afterAction(msg) {
    toast(msg, "ok");
    setTimeout(function () { loadItems(false); }, 500);
  }

  var rematchKey = "";
  var clearKey = "";

  function openModal(id) { $(id).classList.remove("hidden"); }
  function closeModal(id) { $(id).classList.add("hidden"); }

  function bindGrid() {
    $("grid").addEventListener("click", function (ev) {
      var btn = ev.target.closest("button[data-act]");
      if (!btn) return;
      var card = btn.closest(".card");
      if (!card) return;
      var key = card.getAttribute("data-key");
      var it = findItem(key);
      var act = btn.getAttribute("data-act");

      if (act === "rescrape") {
        btn.disabled = true;
        api("POST", "/api/items/rescrape", { key: key, overwrite: true }).then(function () {
          afterAction("已加入重新刮削队列");
        }).catch(function (err) {
          toast(err.message, "error");
        }).then(function () { btn.disabled = false; });
      } else if (act === "rematch") {
        rematchKey = key;
        $("rematchTarget").textContent = "作品：" + (it ? it.title : key) + "（" + (it ? it.folder : "") + "）";
        $("rematchTmdbId").value = (it && it.tmdb_id) ? it.tmdb_id : "";
        $("rematchType").value = (it && it.media_type === "tv") ? "tv" : "movie";
        openModal("modalRematch");
        setTimeout(function () { $("rematchTmdbId").focus(); }, 30);
      } else if (act === "manual") {
        var done = btn.getAttribute("data-done") === "1";
        btn.disabled = true;
        api("POST", "/api/items/manual", { key: key, done: done }).then(function () {
          afterAction(done ? "已标记为手动完成" : "已恢复自动刮削");
        }).catch(function (err) {
          toast(err.message, "error");
        }).then(function () { btn.disabled = false; });
      } else if (act === "clear") {
        clearKey = key;
        $("clearTarget").textContent = "作品：" + (it ? it.title : key) + "（" + (it ? it.folder : "") + "）";
        openModal("modalClear");
      }
    });
  }

  function bindModals() {
    var closers = document.querySelectorAll("[data-close]");
    for (var i = 0; i < closers.length; i++) {
      closers[i].addEventListener("click", function (ev) {
        var modal = ev.target.closest(".modal");
        if (modal) modal.classList.add("hidden");
      });
    }
    // 点击遮罩关闭
    var modals = document.querySelectorAll(".modal");
    for (var j = 0; j < modals.length; j++) {
      modals[j].addEventListener("mousedown", function (ev) {
        if (ev.target.classList.contains("modal")) ev.target.classList.add("hidden");
      });
    }
    document.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") {
        var open = document.querySelectorAll(".modal:not(.hidden)");
        for (var k = 0; k < open.length; k++) open[k].classList.add("hidden");
      }
    });

    $("btnRematchSubmit").addEventListener("click", function () {
      var id = $("rematchTmdbId").value.trim();
      var mt = $("rematchType").value;
      if (!/^\d+$/.test(id)) {
        toast("请输入纯数字的 TMDB ID", "error");
        $("rematchTmdbId").focus();
        return;
      }
      var btn = this;
      btn.disabled = true;
      api("POST", "/api/items/rematch", { key: rematchKey, tmdb_id: id, media_type: mt }).then(function () {
        closeModal("modalRematch");
        afterAction("已提交重新匹配：" + mt + "/" + id);
      }).catch(function (err) {
        toast(err.message, "error");
      }).then(function () { btn.disabled = false; });
    });

    $("btnClearSubmit").addEventListener("click", function () {
      var btn = this;
      btn.disabled = true;
      api("POST", "/api/items/clear", { key: clearKey }).then(function () {
        closeModal("modalClear");
        afterAction("已清除刮削文件并标记为手动完成");
      }).catch(function (err) {
        toast(err.message, "error");
      }).then(function () { btn.disabled = false; });
    });
  }

  /* ---------------- 设置 ---------------- */

  var settingsData = null;

  function applyLocked(root) {
    var locked = (settingsData && settingsData.locked_fields) || [];
    var nodes = root.querySelectorAll("[data-key]");
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var key = el.getAttribute("data-key");
      var isLocked = locked.indexOf(key) >= 0;
      el.disabled = isLocked;
      var field = el.closest(".field") || el.closest(".check");
      if (!field) continue;
      var badge = field.querySelector(".lock-badge");
      if (badge) badge.classList.toggle("hidden", !isLocked);
      field.classList.toggle("locked", isLocked);
    }
  }

  function fillSettings(s) {
    var root = $("settingsForm");
    var nodes = root.querySelectorAll("[data-key]");
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var key = el.getAttribute("data-key");
      var val = s ? s[key] : undefined;
      if (el.type === "checkbox") {
        el.checked = !!val;
      } else if (key === "exclude_dirs") {
        el.value = (val || []).join("\n");
      } else if (val === null || val === undefined) {
        el.value = "";
      } else {
        el.value = String(val);
      }
    }
    applyLocked(root);
  }

  function collectSettings() {
    var base = {};
    var src = (settingsData && settingsData.settings) || {};
    Object.keys(src).forEach(function (k) { base[k] = src[k]; });
    var root = $("settingsForm");
    var nodes = root.querySelectorAll("[data-key]");
    var locked = (settingsData && settingsData.locked_fields) || [];
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var key = el.getAttribute("data-key");
      if (locked.indexOf(key) >= 0) continue;
      if (el.type === "checkbox") {
        base[key] = el.checked;
      } else if (key === "exclude_dirs") {
        base[key] = el.value.split(/\r?\n/).map(function (x) { return x.trim(); }).filter(function (x) { return x !== ""; });
      } else if (el.getAttribute("data-type") === "int") {
        var n = parseInt(el.value, 10);
        base[key] = isNaN(n) ? 0 : n;
      } else {
        base[key] = el.value;
      }
    }
    return base;
  }

  function openSettings() {
    var hint = $("settingsHint");
    hint.textContent = "加载中…";
    openModal("modalSettings");
    api("GET", "/api/settings").then(function (d) {
      settingsData = d;
      fillSettings(d.settings || {});
      var locked = d.locked_fields || [];
      hint.textContent = locked.length
        ? "有 " + locked.length + " 项由环境变量固定，如需修改请调整 docker compose 中的环境变量。"
        : "";
    }).catch(function (err) {
      hint.textContent = "";
      toast("加载设置失败：" + err.message, "error");
    });
  }

  function bindSettings() {
    $("btnSettings").addEventListener("click", openSettings);
    $("btnSettingsSave").addEventListener("click", function () {
      if (!settingsData) return;
      var payload = collectSettings();
      var btn = this;
      btn.disabled = true;
      api("PUT", "/api/settings", payload).then(function (d) {
        settingsData = d;
        fillSettings(d.settings || {});
        closeModal("modalSettings");
        toast("设置已保存", "ok");
        setTimeout(function () { loadItems(false); pollStatus(); }, 400);
      }).catch(function (err) {
        toast("保存失败：" + err.message, "error");
      }).then(function () { btn.disabled = false; });
    });
  }

  /* ---------------- 工具栏与入口 ---------------- */

  function bindToolbar() {
    var searchTimer = null;
    $("searchInput").addEventListener("input", function () {
      var v = this.value.trim();
      clearTimeout(searchTimer);
      searchTimer = setTimeout(function () {
        if (v === state.keyword) return;
        state.keyword = v;
        state.offset = 0;
        loadItems(false);
      }, 260);
    });

    $("statusFilter").addEventListener("change", function () {
      state.status = this.value;
      state.offset = 0;
      loadItems(false);
      pollStatus();
    });
    $("typeFilter").addEventListener("change", function () {
      state.mediaType = this.value;
      state.offset = 0;
      loadItems(false);
    });
    $("sortSelect").addEventListener("change", function () {
      state.sort = this.value;
      state.offset = 0;
      loadItems(false);
    });
    $("btnReload").addEventListener("click", function () {
      loadItems(false);
      pollStatus();
      if ($("logsBox").open) loadLogs();
    });
    $("btnMore").addEventListener("click", function () {
      loadItems(true);
    });
    $("btnScan").addEventListener("click", function () {
      var btn = this;
      btn.disabled = true;
      api("POST", "/api/scan", {}).then(function () {
        toast("已触发全量扫描，稍后自动刷新", "ok");
        setTimeout(pollStatus, 300);
      }).catch(function (err) {
        toast("触发扫描失败：" + err.message, "error");
      }).then(function () {
        setTimeout(function () { btn.disabled = false; }, 800);
      });
    });
    $("stats").addEventListener("click", function (ev) {
      var btn = ev.target.closest("button[data-status]");
      if (!btn) return;
      var st = btn.getAttribute("data-status");
      state.status = (state.status === st) ? "" : st;
      $("statusFilter").value = state.status;
      state.offset = 0;
      loadItems(false);
      pollStatus();
    });
    $("logsBox").addEventListener("toggle", function () {
      if (this.open) loadLogs();
    });
  }

  function boot() {
    bindToolbar();
    bindGrid();
    bindModals();
    bindSettings();
    // 从地址栏恢复筛选，方便刷新后保持
    try {
      var sp = new URLSearchParams(location.search);
      if (sp.get("q")) { state.keyword = sp.get("q"); $("searchInput").value = state.keyword; }
      if (sp.get("status")) { state.status = sp.get("status"); $("statusFilter").value = state.status; }
      if (sp.get("type")) { state.mediaType = sp.get("type"); $("typeFilter").value = state.mediaType; }
      if (sp.get("sort")) { state.sort = sp.get("sort"); $("sortSelect").value = state.sort; }
    } catch (e) { /* ignore */ }

    pollStatus();
    loadItems(false);
    setInterval(pollStatus, 2500);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})();
