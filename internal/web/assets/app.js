(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  var state = {
    keyword: "",
    status: "all",
    mediaType: "all",
    tvUpdating: false,
    dir: "all",
    sort: "added_desc",
    limit: 60,
    loaded: [],
    total: 0,
    hasMore: false,
    stats: { total: 0 },
    loading: false,
    loadingMore: false,
    reqId: 0,
    dryRun: false,
    progress: {},
    dirs: [],
    wasBusy: false
  };

  var detail = {
    key: "",
    item: null,
    data: null,
    loading: false,
    error: "",
    actorsOpen: false,
    season: null,
    reqId: 0
  };

  var rematch = {
    key: "",
    item: null,
    results: [],
    selected: null,
    searching: false,
    applying: false,
    reqId: 0
  };

  var confirmResolve = null;
  var lastStatusSig = "";
  var lastPill = "";
  var reloadTimer = null;
  var toastTimer = null;

  function esc(v) {
    if (v === null || v === undefined) return "";
    return String(v)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function pad2(n) {
    n = Number(n) || 0;
    return n < 10 ? "0" + n : String(n);
  }

  function fmtTime(s) {
    if (!s) return "—";
    var d = new Date(s);
    if (isNaN(d.getTime())) return String(s);
    return d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate()) + " " + pad2(d.getHours()) + ":" + pad2(d.getMinutes());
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

  function toast(msg, kind) {
    var el = $("toast");
    el.textContent = msg;
    el.className = "toast " + (kind || "ok");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      el.className = "toast hidden";
    }, 3600);
  }

  /* ---------------- 状态与文案 ---------------- */

  function statusInfo(it) {
    if (!it) return { key: "miss", cls: "miss", label: "待刮削", hint: "" };
    if (it.manual_done) {
      return { key: "manual", cls: "manual", label: "已完成", hint: "已手动标记完成，不再自动刮削；需要时可用「重新刮削」恢复" };
    }
    if (it.status === "doubt") {
      return { key: "doubt", cls: "doubt", label: "匹配存疑", hint: "自动匹配结果需要确认；正确可点「确认当前匹配」，不正确可点「重新匹配」" };
    }
    if (it.status === "miss") {
      return { key: "miss", cls: "miss", label: "待刮削", hint: "待刮削：根目录缺 nfo/海报，或未收录作品可「标记完成」" };
    }
    var hint = "根目录 nfo / 海报已齐备";
    if (it.media_type === "tv" && it.tv_state === "updating") hint = "已刮削 · 追更中";
    if (it.status === "incomplete") hint = "已刮削，但本地集数多于 TMDB 或季信息不一致，请检查命名";
    return { key: "ok", cls: "ok", label: "已刮削", hint: hint };
  }

  function tvProgress(it) {
    if (it.media_type !== "tv") {
      return it.file_count > 1 ? it.file_count + " 个文件" : "";
    }
    if (it.tv_state === "ended") return "完结";
    var local = Number(it.ep_local || 0);
    var tmdb = Number(it.ep_tmdb || 0);
    if (local > 0 && tmdb > 0) return local + "/" + tmdb + " 集";
    if (local > 0) return local + " 集 · 更新中";
    if (it.status === "miss") return "";
    return "更新中";
  }

  function metaLine(it) {
    var parts = [it.media_type === "tv" ? "剧集" : "电影"];
    if (it.year) parts.push(it.year);
    var extra = tvProgress(it);
    if (extra) parts.push(extra);
    return parts.join(" · ");
  }

  function findItem(key) {
    for (var i = 0; i < state.loaded.length; i++) {
      if (state.loaded[i].key === key) return state.loaded[i];
    }
    return null;
  }

  function hasFilters() {
    return !!(state.keyword || state.status !== "all" || state.mediaType !== "all" || state.tvUpdating || state.dir !== "all");
  }

  /* ---------------- 顶栏状态与进度 ---------------- */

  function isBusy(p) {
    return !!(p.scanning || p.scraping || (p.queue_len || 0) > 0);
  }

  function renderPill(p) {
    var busy = isBusy(p);
    var pillEl = $("statusPill");
    var text, cls;
    if (busy) {
      if (p.scanning) text = "扫描中";
      else if (p.current) text = "刮削中 · " + p.current;
      else text = "处理中（队列 " + (p.queue_len || 0) + "）";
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
    if (!isBusy(p)) {
      bar.classList.add("hidden");
      return;
    }
    var text, side = [];
    if (p.scanning) text = "正在扫描媒体目录…";
    else if (p.current) text = "刮削进行中… " + p.current;
    else text = p.last_message || "刮削进行中…";
    if ((p.queue_len || 0) > 0) side.push("队列 " + p.queue_len);
    $("progressText").textContent = text;
    $("progressSide").textContent = side.join(" · ");
    bar.classList.remove("hidden");
  }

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
      var p = d.progress || {};
      state.progress = p;
      renderPill(p);
      renderProgress(p);

      var busy = isBusy(p);
      var wasBusy = state.wasBusy;
      state.wasBusy = busy;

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
          reloadTimer = setTimeout(function () { refreshAfterChange(); }, 450);
        }
      }
      if (wasBusy && !busy) refreshAfterChange();
      if ($("logsBox").open) loadLogs();
    }).catch(function (err) {
      var pillEl = $("statusPill");
      pillEl.className = "pill err";
      pillEl.innerHTML = '<i class="dot"></i><span>连接中断</span>';
      $("rootPath").textContent = "无法连接后端服务：" + err.message;
    });
  }

  function refreshAfterChange() {
    if (state.loading) return;
    loadItems(false);
    if (detail.key && !$("modalDetail").classList.contains("hidden")) {
      loadDetail(detail.key, true);
    }
  }

  /* ---------------- 海报墙 ---------------- */

  function cardHTML(it) {
    var title = it.title || "未命名";
    var info = statusInfo(it);
    var scraping = state.progress && state.progress.current === it.key && state.progress.scraping;
    var poster = it.poster_url
      ? '<img src="' + esc(it.poster_url) + '" alt="" loading="lazy" onerror="this.remove()">'
      : '<span class="card-placeholder">' + esc(title.charAt(0)) + '</span>';
    return '<button type="button" class="card" data-key="' + esc(it.key) + '" aria-label="查看《' + esc(title) + '》详情" aria-description="' + esc(info.label) + '">' +
      '<span class="card-poster">' + poster +
      '<span class="card-mark ' + info.cls + '" title="' + esc(info.hint) + '">' + esc(info.label) + '</span>' +
      (it.media_type === "tv" && it.tv_state === "updating" ? '<span class="card-updating">追更</span>' : '') +
      (scraping ? '<span class="card-scraping"><span class="spinner"></span>刮削中</span>' : '') +
      '</span>' +
      '<span class="card-body">' +
      '<span class="card-title" title="' + esc(title) + '">' + esc(title) + '</span>' +
      '<span class="card-meta">' + esc(metaLine(it)) + '</span>' +
      '</span></button>';
  }

  function renderCount() {
    $("wallCount").textContent = state.total > 0 ? state.total + " 部" : "";
  }

  function renderFoot() {
    var el = $("wallFoot");
    if (state.loadingMore) {
      el.textContent = "正在加载更多…";
    } else if (state.hasMore) {
      el.textContent = "继续下滑加载更多（" + state.loaded.length + " / " + state.total + "）";
    } else if (state.total > 0) {
      el.textContent = "已加载全部 " + state.total + " 项";
    } else {
      el.textContent = "";
    }
  }

  function renderItems() {
    var grid = $("grid");
    var empty = $("empty");
    var totalAll = state.stats && typeof state.stats.total === "number" ? state.stats.total : 0;
    if (!state.loaded.length) {
      grid.innerHTML = "";
      grid.classList.add("hidden");
      empty.classList.remove("hidden");
      if (totalAll === 0 && !hasFilters()) {
        $("emptyTitle").textContent = "这个库还没有刮削结果";
        $("emptyDesc").textContent = "把整理好的 .strm 影视目录放进媒体根目录，程序会自动扫描并写入 nfo / 海报。";
        $("btnScanEmpty").classList.remove("hidden");
      } else {
        $("emptyTitle").textContent = "没有符合筛选的条目";
        $("emptyDesc").textContent = "试试切换筛选或清空搜索。";
        $("btnScanEmpty").classList.add("hidden");
      }
      return;
    }
    empty.classList.add("hidden");
    grid.classList.remove("hidden");
    var html = "";
    for (var i = 0; i < state.loaded.length; i++) html += cardHTML(state.loaded[i]);
    grid.innerHTML = html;
  }

  function buildQuery(offset) {
    var q = new URLSearchParams();
    if (state.keyword) q.set("q", state.keyword);
    if (state.status && state.status !== "all") q.set("status", state.status);
    if (state.mediaType && state.mediaType !== "all") q.set("media_type", state.mediaType);
    if (state.tvUpdating) q.set("tv_state", "updating");
    if (state.dir && state.dir !== "all") q.set("dir", state.dir);
    q.set("sort", state.sort || "added_desc");
    q.set("limit", String(state.limit));
    q.set("offset", String(offset || 0));
    return q.toString();
  }

  function loadItems(append) {
    if (append) {
      if (!state.hasMore || state.loadingMore || state.loading) return Promise.resolve();
      state.loadingMore = true;
    } else {
      state.loading = true;
    }
    var reqId = ++state.reqId;
    var offset = append ? state.loaded.length : 0;
    renderFoot();
    return api("GET", "/api/items?" + buildQuery(offset)).then(function (d) {
      if (reqId !== state.reqId) return;
      var items = d.items || [];
      state.loaded = append ? state.loaded.concat(items) : items;
      state.total = Number(d.total || 0);
      state.hasMore = !!d.has_more;
      if (d.stats) state.stats = d.stats;
      state.loading = false;
      state.loadingMore = false;
      renderItems();
      renderCount();
      renderFoot();
    }).catch(function (err) {
      if (reqId !== state.reqId) return;
      state.loading = false;
      state.loadingMore = false;
      renderFoot();
      toast("加载海报墙失败：" + err.message, "error");
    });
  }

  function resetAndLoad() {
    state.loading = false;
    state.loadingMore = false;
    state.loaded = [];
    state.total = 0;
    state.hasMore = false;
    renderItems();
    renderCount();
    loadItems(false);
  }

  var io = null;
  function setupObserver() {
    if (io || !("IntersectionObserver" in window)) return;
    io = new IntersectionObserver(function (entries) {
      for (var i = 0; i < entries.length; i++) {
        if (entries[i].isIntersecting && state.hasMore && !state.loadingMore && !state.loading) {
          loadItems(true);
        }
      }
    }, { root: null, rootMargin: "320px 0px" });
    io.observe($("sentinel"));
  }

  function loadDirs() {
    return api("GET", "/api/dirs").then(function (d) {
      state.dirs = d.dirs || [];
      var sel = $("dirFilter");
      var cur = state.dir || "all";
      var html = '<option value="all">全部目录</option>';
      var found = false;
      for (var i = 0; i < state.dirs.length; i++) {
        var name = state.dirs[i];
        if (name === cur) found = true;
        html += '<option value="' + esc(name) + '"' + (name === cur ? " selected" : "") + '>' + esc(name) + '</option>';
      }
      if (!found) cur = "all";
      state.dir = cur;
      sel.innerHTML = html;
      sel.value = cur;
    }).catch(function () { /* 忽略目录加载失败 */ });
  }

  /* ---------------- 详情 ---------------- */

  function openDetail(key) {
    detail.key = key;
    detail.item = findItem(key);
    detail.data = null;
    detail.loading = true;
    detail.error = "";
    detail.actorsOpen = false;
    detail.season = null;
    $("detailTitle").textContent = detail.item ? detail.item.title : "作品详情";
    $("modalDetail").classList.remove("hidden");
    renderDetailNav();
    renderDetail();
    loadDetail(key, false);
  }

  function closeDetail() {
    detail.reqId++;
    detail.key = "";
    detail.item = null;
    detail.data = null;
    detail.loading = false;
    detail.error = "";
    $("modalDetail").classList.add("hidden");
  }

  function loadDetail(key, silent) {
    var reqId = ++detail.reqId;
    detail.loading = true;
    if (!silent) renderDetail();
    api("GET", "/api/items/detail?key=" + encodeURIComponent(key)).then(function (d) {
      if (reqId !== detail.reqId || detail.key !== key) return;
      detail.loading = false;
      detail.error = "";
      detail.data = d;
      if (d.title) $("detailTitle").textContent = d.title;
      var seasons = d.seasons || [];
      if (detail.season === null && seasons.length) {
        detail.season = seasons[seasons.length - 1].season;
      } else if (seasons.length) {
        var ok = false;
        for (var i = 0; i < seasons.length; i++) if (seasons[i].season === detail.season) ok = true;
        if (!ok) detail.season = seasons[seasons.length - 1].season;
      }
      renderDetail();
    }).catch(function (err) {
      if (reqId !== detail.reqId || detail.key !== key) return;
      detail.loading = false;
      detail.error = err.message;
      renderDetail();
    });
  }

  function renderDetailNav() {
    var many = state.loaded.length > 1;
    $("btnPrevWork").classList.toggle("hidden", !many);
    $("btnNextWork").classList.toggle("hidden", !many);
  }

  function actionBtn(act, label, cls, extra) {
    return '<button type="button" class="btn ' + (cls || "") + '" data-act="' + act + '"' + (extra || "") + '>' + esc(label) + '</button>';
  }

  function renderDetail() {
    var body = $("detailBody");
    var it = detail.data;
    var base = detail.item;
    if (!it) {
      if (detail.error) {
        body.innerHTML = '<div class="detail-loading" style="flex-direction:column;gap:10px"><span>读取作品资料失败：' + esc(detail.error) + '</span><button type="button" class="btn" data-act="retry-detail">重试</button></div>';
      } else {
        body.innerHTML = '<div class="detail-loading"><span class="spinner"></span><span>读取作品资料…</span></div>';
      }
      return;
    }
    var title = it.title || "未命名";
    var info = statusInfo(it);
    var actKey = it.key || (base && base.key) || detail.key;
    var mediaLabel = it.media_type === "tv" ? "剧集" : "电影";
    var tvLabel = it.media_type === "tv" ? (it.tv_state === "ended" ? "完结" : "追更中") : "";
    var poster = it.poster_url
      ? '<img src="' + esc(it.poster_url) + '" alt="" onerror="this.remove()">'
      : '<span class="card-placeholder">' + esc(title.charAt(0)) + '</span>';

    var facts = [];
    if (it.rating) {
      facts.push('<span class="detail-score" aria-label="评分 ' + Number(it.rating).toFixed(1) + ' 分，满分 10 分">★ ' + Number(it.rating).toFixed(1) + '</span>');
    }
    if (it.year) facts.push('<span>' + esc(it.year) + '</span>');
    facts.push('<span>' + esc(mediaLabel) + '</span>');
    if (tvLabel) facts.push('<span>' + esc(tvLabel) + '</span>');
    facts.push('<span class="badge ' + info.cls + '" title="' + esc(info.hint) + '">' + esc(info.label) + '</span>');

    var tags = (it.genres || []).map(function (g) { return '<li>' + esc(g) + '</li>'; }).join('');

    var acts = [];
    if (it.status === "doubt" && it.has_nfo && it.has_poster) {
      acts.push(actionBtn("confirm", "确认当前匹配", "primary"));
    }
    acts.push(actionBtn("rematch", "重新匹配", ""));
    acts.push(actionBtn("rescrape", "重新刮削", ""));
    if (it.manual_done) {
      acts.push(actionBtn("manual", "恢复待刮削", "", ' data-done="0"'));
    } else if (it.media_type === "tv" && it.has_nfo && it.has_poster) {
      acts.push(it.finished
        ? actionBtn("finish", "取消完结", "", ' data-finished="0"')
        : actionBtn("finish", "设为完结", "", ' data-finished="1"'));
    } else {
      acts.push(actionBtn("manual", "标记完成", "", ' data-done="1"'));
    }
    if (String(it.tmdb_id || "").trim()) {
      acts.push(actionBtn("clear", "取消匹配并完成", "danger"));
    }

    var html = '<div class="detail-hero">' +
      '<div class="detail-poster" data-act="zoom-poster" title="点击放大">' + poster + '</div>' +
      '<div class="detail-main">' +
      '<h2 class="detail-name">' + esc(title) + '</h2>' +
      '<div class="detail-facts">' + facts.join("") + '</div>' +
      (tags ? '<ul class="detail-tags" aria-label="作品标签">' + tags + '</ul>' : '') +
      '<div class="detail-actions" role="group" aria-label="刮削操作">' + acts.join("") + '</div>' +
      '</div></div>';

    html += '<div class="detail-cols"><div class="detail-story">';

    // 简介
    html += '<section><h3>简介</h3><p>' + esc(it.overview || "暂无简介") + '</p></section>';

    // 演职人员
    var actors = it.actors || [];
    if (actors.length) {
      var shown = detail.actorsOpen ? actors : actors.slice(0, 6);
      html += '<section><div class="actors-head"><h3>演职人员</h3>' +
        (actors.length > 6
          ? '<button type="button" class="btn ghost" style="padding:4px 10px;font-size:12px" data-act="toggle-actors">' + (detail.actorsOpen ? "收起" : "查看全部 " + actors.length + " 人") + '</button>'
          : '') +
        '</div><ul class="actors">' +
        shown.map(function (a) {
          return '<li class="actor"><span class="actor-avatar">' + esc((a.name || "?").charAt(0)) + '</span>' +
            '<span class="actor-text"><strong>' + esc(a.name) + '</strong>' +
            (a.role ? '<small>' + esc(a.role) + '</small>' : '') + '</span></li>';
        }).join("") + '</ul></section>';
    }

    // 分集
    var seasons = it.seasons || [];
    if (seasons.length) {
      var cur = seasons[0];
      for (var i = 0; i < seasons.length; i++) {
        if (seasons[i].season === detail.season) cur = seasons[i];
      }
      html += '<section><div class="actors-head"><h3>分集</h3>';
      if (seasons.length > 1) {
        html += '<div class="season-bar">季度 <select id="detailSeason" class="select" aria-label="选择季度">' +
          seasons.map(function (s) {
            var name = s.season === 0 ? "特别篇" : "第 " + s.season + " 季";
            return '<option value="' + s.season + '"' + (s.season === cur.season ? " selected" : "") + '>' + esc(name + " · " + s.count + " 集") + '</option>';
          }).join("") + '</select></div>';
      } else {
        html += '<span class="hint">' + esc((cur.season === 0 ? "特别篇" : "第 " + cur.season + " 季") + " · " + cur.count + " 集") + '</span>';
      }
      html += '</div>';
      if (cur.episodes && cur.episodes.length) {
        html += '<ul class="episode-list">' + cur.episodes.map(function (ep) {
          var epTitle = ep.title || ("第 " + ep.episode + " 集");
          return '<li class="episode-row">' +
            '<span class="ep-thumb">' + (ep.thumb_url ? '<img src="' + esc(ep.thumb_url) + '" alt="" loading="lazy">' : '') + '</span>' +
            '<span class="ep-num">E' + pad2(ep.episode) + '</span>' +
            '<span class="ep-title" title="' + esc(epTitle) + '">' + esc(epTitle) + '</span>' +
            '<span class="ep-state ' + (ep.scraped ? "ok" : "miss") + '">' + (ep.scraped ? "已刮削" : "待刮削") + '</span>' +
            '</li>';
        }).join("") + '</ul>';
      } else {
        html += '<p class="hint">这个季度还没有分集。</p>';
      }
      html += '</section>';
    }

    html += '</div><aside class="detail-info" aria-label="刮削信息">' +
      '<div class="info-head"><h3>刮削信息</h3><span class="badge ' + info.cls + '" title="' + esc(info.hint) + '">' + esc(info.label) + '</span></div>' +
      '<dl class="info-list">' +
      '<div><dt>TMDB</dt><dd>' + (String(it.tmdb_id || "").trim()
        ? '<a href="https://www.themoviedb.org/' + (it.media_type === "tv" ? "tv" : "movie") + '/' + encodeURIComponent(it.tmdb_id) + '" target="_blank" rel="noopener noreferrer">' + esc(it.tmdb_id) + ' ↗</a>'
        : '<span>—</span>') + '</dd></div>' +
      '<div><dt>STRM 文件</dt><dd>' + esc(it.file_count || 0) + ' 个</dd></div>' +
      '<div><dt>最后刮削</dt><dd>' + esc(fmtTime(it.last_scrape_at)) + '</dd></div>' +
      '</dl>' +
      '<div class="info-path">本地位置<br>' + esc(it.path || "/" + actKey) + '</div>' +
      (it.last_error ? '<div class="info-error" title="' + esc(it.last_error) + '">' + esc(it.last_error) + '</div>' : '') +
      '</aside></div>';

    body.innerHTML = html;
  }

  function rerenderDetailPreserveScroll() {
    var body = $("detailBody");
    var top = body.scrollTop;
    renderDetail();
    body.scrollTop = top;
  }

  function navigateDetail(delta) {
    if (!state.loaded.length || !detail.key) return;
    var idx = -1;
    for (var i = 0; i < state.loaded.length; i++) {
      if (state.loaded[i].key === detail.key) { idx = i; break; }
    }
    if (idx < 0) idx = 0;
    var next = (idx + delta + state.loaded.length) % state.loaded.length;
    openDetail(state.loaded[next].key);
  }

  function runAction(promise, okMsg) {
    return promise.then(function () {
      toast(okMsg, "ok");
      refreshAfterChange();
      setTimeout(refreshAfterChange, 900);
    }).catch(function (err) {
      toast(err.message, "error");
    });
  }

  function handleDetailAction(act, el) {
    var it = detail.data;
    if (!it) return;
    var title = (it.title || "该影片").trim();
    if (act === "toggle-actors") {
      detail.actorsOpen = !detail.actorsOpen;
      rerenderDetailPreserveScroll();
      return;
    }
    if (act === "retry-detail") {
      loadDetail(detail.key, false);
      return;
    }
    if (act === "zoom-poster") {
      openPosterPreview(it.poster_url, title);
      return;
    }
    if (act === "confirm") {
      runAction(api("POST", "/api/items/confirm", { key: detail.key }), "已确认当前匹配");
      return;
    }
    if (act === "manual") {
      var done = el.getAttribute("data-done") === "1";
      if (!done) {
        runAction(api("POST", "/api/items/manual", { key: detail.key, done: false }), "已恢复待刮削");
        return;
      }
      confirmDialog({
        title: "标记完成",
        message: "将「" + title + "」标记为完成：该作品将不再自动匹配 TMDB，需要时可用「重新刮削」恢复。确定继续？",
        confirmText: "标记完成"
      }).then(function (ok) {
        if (!ok) return;
        runAction(api("POST", "/api/items/manual", { key: detail.key, done: true }), "已标记完成");
      });
      return;
    }
    if (act === "finish") {
      var finished = el.getAttribute("data-finished") === "1";
      if (!finished) {
        runAction(api("POST", "/api/items/finish", { key: detail.key, finished: false }), "已取消完结");
        return;
      }
      confirmDialog({
        title: "设为完结",
        message: "将「" + title + "」设为完结：之后即使 TMDB 或本地有新集，刮削也不会再处理该目录。需要时可用「重新刮削」。确定继续？",
        confirmText: "设为完结"
      }).then(function (ok) {
        if (!ok) return;
        runAction(api("POST", "/api/items/finish", { key: detail.key, finished: true }), "已设为完结");
      });
      return;
    }
    if (act === "rescrape") {
      runAction(api("POST", "/api/items/rescrape", { key: detail.key, overwrite: true }), "已开始后台重新刮削");
      return;
    }
    if (act === "clear") {
      requestClearMatch(detail.key, title).then(function (ok) {
        if (ok && detail.key) loadDetail(detail.key, true);
      });
      return;
    }
    if (act === "rematch") {
      openRematch();
    }
  }

  function requestClearMatch(key, title) {
    return confirmDialog({
      title: "取消错误匹配",
      message: "确认「" + title + "」在 TMDB 中没有对应影片？将清理由 STRM 刮削生成的匹配元数据并标记完成，网盘文件和 STRM 文件不受影响。",
      confirmText: "取消匹配并完成",
      danger: true
    }).then(function (ok) {
      if (!ok) return false;
      return api("POST", "/api/items/clear", { key: key }).then(function () {
        toast("已取消匹配并标记完成", "ok");
        refreshAfterChange();
        setTimeout(refreshAfterChange, 900);
        return true;
      }).catch(function (err) {
        toast("取消匹配失败：" + err.message, "error");
        return false;
      });
    });
  }

  /* ---------------- 重新匹配 ---------------- */

  function openRematch() {
    var it = detail.data || detail.item;
    if (!it) return;
    rematch.key = it.key || detail.key;
    rematch.item = it;
    rematch.results = [];
    rematch.selected = null;
    rematch.searching = false;
    rematch.applying = false;
    rematch.reqId++;
    $("rematchPath").textContent = it.path || ("/" + (it.key || ""));
    $("rematchType").value = it.media_type === "tv" ? "tv" : "movie";
    $("rematchQuery").value = it.title || "";
    $("rematchResults").innerHTML = '<p class="match-hint">填写片名或 TMDB ID 后点击「搜索」，可凭海报和类型选择</p>';
    $("btnRematchApply").disabled = true;
    $("btnRematchApply").textContent = "应用匹配";
    $("btnRematchNone").classList.toggle("hidden", !String(it.tmdb_id || "").trim());
    $("modalRematch").classList.remove("hidden");
    setTimeout(function () { $("rematchQuery").focus(); }, 30);
  }

  function renderRematchResults() {
    var box = $("rematchResults");
    if (rematch.searching) {
      box.innerHTML = '<p class="match-hint">搜索中…</p>';
      $("btnRematchApply").disabled = true;
      return;
    }
    if (!rematch.results.length) {
      box.innerHTML = '<p class="match-hint">填写片名或 TMDB ID 后点击「搜索」，可凭海报和类型选择</p>';
      $("btnRematchApply").disabled = true;
      return;
    }
    box.innerHTML = rematch.results.map(function (c, idx) {
      var title = c.title || c.original_title || "未命名";
      var isTV = c.media_type === "tv";
      return '<button type="button" class="match-card' + (rematch.selected === idx ? " active" : "") + '" data-idx="' + idx + '">' +
        '<span class="match-poster" data-zoom="' + idx + '" title="' + (c.poster_url ? "点击放大" : "") + '">' +
        (c.poster_url ? '<img src="' + esc(c.poster_url) + '" alt="" loading="lazy">' : '无图') + '</span>' +
        '<span class="match-info">' +
        '<span class="match-title" title="' + esc(title) + '">' + esc(title) + '</span>' +
        '<span class="match-meta">' +
        '<span class="match-type-tag' + (isTV ? " tv" : "") + '">' + (isTV ? "剧集" : "电影") + '</span>' +
        (c.year ? '<span>' + esc(c.year) + '</span>' : '') +
        (c.rating ? '<span class="match-score">★ ' + Number(c.rating).toFixed(1) + '</span>' : '') +
        '<span>TMDB ' + esc(c.id) + '</span>' +
        '</span>' +
        (c.overview ? '<span class="match-overview">' + esc(c.overview) + '</span>' : '') +
        '</span></button>';
    }).join("");
    $("btnRematchApply").disabled = rematch.selected === null;
  }

  function rematchSearch() {
    var q = $("rematchQuery").value.trim();
    if (!q) {
      toast("请输入片名或 TMDB ID", "error");
      $("rematchQuery").focus();
      return;
    }
    var mt = $("rematchType").value;
    var reqId = ++rematch.reqId;
    rematch.searching = true;
    rematch.results = [];
    rematch.selected = null;
    renderRematchResults();
    api("GET", "/api/tmdb/search?q=" + encodeURIComponent(q) + "&media_type=" + encodeURIComponent(mt)).then(function (d) {
      if (reqId !== rematch.reqId) return;
      rematch.results = d.results || [];
      rematch.selected = rematch.results.length ? 0 : null;
      if (!rematch.results.length) toast("没有找到候选", "error");
    }).catch(function (err) {
      if (reqId !== rematch.reqId) return;
      rematch.results = [];
      rematch.selected = null;
      toast("搜索失败：" + err.message, "error");
    }).then(function () {
      if (reqId !== rematch.reqId) return;
      rematch.searching = false;
      renderRematchResults();
    });
  }

  function applyRematch() {
    if (rematch.selected === null || rematch.applying) return;
    var c = rematch.results[rematch.selected];
    if (!c) return;
    rematch.applying = true;
    $("btnRematchApply").disabled = true;
    $("btnRematchApply").textContent = "应用中…";
    api("POST", "/api/items/rematch", {
      key: rematch.key,
      tmdb_id: String(c.id),
      media_type: c.media_type
    }).then(function () {
      $("modalRematch").classList.add("hidden");
      toast("已开始后台重新匹配", "ok");
      refreshAfterChange();
      setTimeout(refreshAfterChange, 900);
    }).catch(function (err) {
      toast("应用匹配失败：" + err.message, "error");
    }).then(function () {
      rematch.applying = false;
      $("btnRematchApply").textContent = "应用匹配";
      $("btnRematchApply").disabled = rematch.selected === null;
    });
  }

  /* ---------------- 弹窗工具 ---------------- */

  function confirmDialog(opts) {
    return new Promise(function (resolve) {
      confirmResolve = resolve;
      $("confirmTitle").textContent = opts.title || "确认";
      $("confirmMsg").textContent = opts.message || "";
      var ok = $("confirmOk");
      ok.textContent = opts.confirmText || "确定";
      ok.className = "btn " + (opts.danger ? "danger" : "primary");
      $("confirmCancel").textContent = opts.cancelText || "取消";
      $("modalConfirm").classList.remove("hidden");
    });
  }

  function settleConfirm(ok) {
    $("modalConfirm").classList.add("hidden");
    var resolve = confirmResolve;
    confirmResolve = null;
    if (resolve) resolve(ok);
  }

  function openPosterPreview(url, alt) {
    if (!url) return;
    var img = $("posterPreviewImg");
    img.src = url;
    img.alt = alt || "海报预览";
    $("posterPreview").classList.remove("hidden");
  }

  function closePosterPreview() {
    $("posterPreview").classList.add("hidden");
    $("posterPreviewImg").removeAttribute("src");
  }

  function closeModalEl(modal) {
    if (!modal) return;
    modal.classList.add("hidden");
    if (modal.id === "modalDetail") closeDetail();
    if (modal.id === "modalRematch") rematch.reqId++;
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
    $("modalSettings").classList.remove("hidden");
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

  function saveSettings() {
    if (!settingsData) return;
    var btn = $("btnSettingsSave");
    btn.disabled = true;
    api("PUT", "/api/settings", collectSettings()).then(function (d) {
      settingsData = d;
      fillSettings(d.settings || {});
      $("modalSettings").classList.add("hidden");
      toast("设置已保存", "ok");
      refreshAfterChange();
      loadDirs();
      pollStatus();
    }).catch(function (err) {
      toast("保存失败：" + err.message, "error");
    }).then(function () {
      btn.disabled = false;
    });
  }

  /* ---------------- 事件绑定 ---------------- */

  function bindToolbar() {
    var searchTimer = null;
    $("searchInput").addEventListener("input", function () {
      var v = this.value.trim();
      clearTimeout(searchTimer);
      searchTimer = setTimeout(function () {
        if (v === state.keyword) return;
        state.keyword = v;
        resetAndLoad();
      }, 260);
    });

    $("typeSeg").addEventListener("click", function (ev) {
      var btn = ev.target.closest("button[data-type]");
      if (!btn) return;
      state.mediaType = btn.getAttribute("data-type");
      state.tvUpdating = false;
      $("btnUpdating").setAttribute("aria-pressed", "false");
      var all = $("typeSeg").querySelectorAll("button");
      for (var i = 0; i < all.length; i++) all[i].classList.toggle("active", all[i] === btn);
      resetAndLoad();
    });

    $("btnUpdating").addEventListener("click", function () {
      state.tvUpdating = !state.tvUpdating;
      this.setAttribute("aria-pressed", state.tvUpdating ? "true" : "false");
      if (state.tvUpdating) {
        state.mediaType = "tv";
        var all = $("typeSeg").querySelectorAll("button");
        for (var i = 0; i < all.length; i++) {
          all[i].classList.toggle("active", all[i].getAttribute("data-type") === "tv");
        }
      }
      resetAndLoad();
    });

    $("statusFilter").addEventListener("change", function () {
      state.status = this.value || "all";
      resetAndLoad();
    });

    $("dirFilter").addEventListener("change", function () {
      state.dir = this.value || "all";
      resetAndLoad();
    });

    $("sortSelect").addEventListener("change", function () {
      state.sort = this.value || "added_desc";
      resetAndLoad();
    });

    $("btnRefresh").addEventListener("click", function () {
      var btn = this;
      btn.disabled = true;
      api("POST", "/api/scan", {}).then(function () {
        toast("已触发重建刮削索引", "ok");
        loadDirs();
        refreshAfterChange();
        setTimeout(pollStatus, 400);
      }).catch(function (err) {
        toast("重建索引失败：" + err.message, "error");
      }).then(function () {
        setTimeout(function () { btn.disabled = false; }, 700);
      });
    });

    function triggerScan(btn) {
      if (btn) btn.disabled = true;
      api("POST", "/api/scan", {}).then(function () {
        toast("已开始刮削", "ok");
        setTimeout(pollStatus, 300);
      }).catch(function (err) {
        toast("启动刮削失败：" + err.message, "error");
      }).then(function () {
        if (btn) setTimeout(function () { btn.disabled = false; }, 700);
      });
    }
    $("btnScanTop").addEventListener("click", function () { triggerScan(this); });
    $("btnScanEmpty").addEventListener("click", function () { triggerScan(this); });

    $("btnNaming").addEventListener("click", function () {
      $("modalNaming").classList.remove("hidden");
    });

    $("wallFoot").addEventListener("click", function () {
      if (state.hasMore && !state.loadingMore && !state.loading) loadItems(true);
    });
    window.addEventListener("scroll", function () {
      if (!state.hasMore || state.loadingMore || state.loading) return;
      if (window.innerHeight + window.scrollY >= document.body.offsetHeight - 360) loadItems(true);
    }, { passive: true });

    $("logsBox").addEventListener("toggle", function () {
      if (this.open) loadLogs();
    });
  }

  function bindGrid() {
    $("grid").addEventListener("click", function (ev) {
      var card = ev.target.closest(".card");
      if (!card) return;
      var key = card.getAttribute("data-key");
      if (key) openDetail(key);
    });
  }

  function bindDetail() {
    $("detailBody").addEventListener("click", function (ev) {
      var el = ev.target.closest("[data-act]");
      if (el) {
        handleDetailAction(el.getAttribute("data-act"), el);
      }
    });
    $("detailBody").addEventListener("change", function (ev) {
      if (ev.target && ev.target.id === "detailSeason") {
        detail.season = parseInt(ev.target.value, 10);
        rerenderDetailPreserveScroll();
      }
    });
    $("btnPrevWork").addEventListener("click", function () { navigateDetail(-1); });
    $("btnNextWork").addEventListener("click", function () { navigateDetail(1); });
  }

  function bindRematch() {
    $("btnRematchSearch").addEventListener("click", rematchSearch);
    $("rematchQuery").addEventListener("keydown", function (ev) {
      if (ev.key === "Enter") {
        ev.preventDefault();
        rematchSearch();
      }
    });
    $("rematchResults").addEventListener("click", function (ev) {
      var zoom = ev.target.closest("[data-zoom]");
      if (zoom) {
        ev.stopPropagation();
        var zc = rematch.results[parseInt(zoom.getAttribute("data-zoom"), 10)];
        if (zc && zc.poster_url) {
          openPosterPreview(zc.poster_url.replace("size=w185", "size=w500"), zc.title || "海报预览");
        }
        return;
      }
      var card = ev.target.closest(".match-card");
      if (!card) return;
      var idx = parseInt(card.getAttribute("data-idx"), 10);
      if (isNaN(idx)) return;
      rematch.selected = idx;
      var cards = $("rematchResults").querySelectorAll(".match-card");
      for (var i = 0; i < cards.length; i++) {
        cards[i].classList.toggle("active", i === idx);
      }
      $("btnRematchApply").disabled = rematch.applying;
    });
    $("btnRematchApply").addEventListener("click", applyRematch);
    $("btnRematchNone").addEventListener("click", function () {
      var it = rematch.item || detail.data;
      if (!it || !String(it.tmdb_id || "").trim()) return;
      var key = rematch.key;
      requestClearMatch(key, it.title || "该影片").then(function (ok) {
        if (ok) {
          $("modalRematch").classList.add("hidden");
          if (detail.key) loadDetail(detail.key, true);
        }
      });
    });
  }

  function bindModals() {
    var closers = document.querySelectorAll("[data-close]");
    for (var i = 0; i < closers.length; i++) {
      closers[i].addEventListener("click", function (ev) {
        var modal = ev.target.closest(".modal");
        if (modal) closeModalEl(modal);
      });
    }
    var modals = document.querySelectorAll(".modal");
    for (var j = 0; j < modals.length; j++) {
      modals[j].addEventListener("mousedown", function (ev) {
        if (ev.target !== this) return;
        if (this.id === "modalConfirm") settleConfirm(false);
        else closeModalEl(this);
      });
    }
    $("confirmOk").addEventListener("click", function () { settleConfirm(true); });
    $("confirmCancel").addEventListener("click", function () { settleConfirm(false); });

    $("posterPreview").addEventListener("click", function (ev) {
      if (ev.target.id !== "posterPreviewImg") closePosterPreview();
    });

    document.addEventListener("keydown", function (ev) {
      if (ev.key !== "Escape") return;
      if (!$("posterPreview").classList.contains("hidden")) {
        closePosterPreview();
        return;
      }
      if (!$("modalConfirm").classList.contains("hidden")) {
        settleConfirm(false);
        return;
      }
      var open = document.querySelectorAll(".modal:not(.hidden)");
      for (var k = open.length - 1; k >= 0; k--) closeModalEl(open[k]);
    });
  }

  function bindSettings() {
    $("btnSettings").addEventListener("click", openSettings);
    $("btnSettings2").addEventListener("click", openSettings);
    $("btnSettingsSave").addEventListener("click", saveSettings);
  }

  function boot() {
    bindToolbar();
    bindGrid();
    bindDetail();
    bindRematch();
    bindModals();
    bindSettings();
    setupObserver();
    loadDirs();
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
