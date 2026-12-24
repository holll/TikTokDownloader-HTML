// ── API helpers ────────────────────────────────────────────────
async function fetchJSON(url, options) {
  const res = await fetch(url, options);
  if (!res.ok) {
    var error = new Error('HTTP ' + res.status);
    error.status = res.status;
    throw error;
  }
  return res.json();
}

// ── HTML escape helper ────────────────────────────────────────
function escapeHTML(s) {
  if (!s) return '';
  return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

// ── Retry block + pagination helpers ──────────────────────────
function setListStatus(message, container, append) {
  var status = document.getElementById('list-status');
  var tail = document.getElementById('list-tail-status');
  if (status) status.textContent = append ? '' : message;
  if (tail) tail.textContent = append ? message : '';
  if (container) container.setAttribute('aria-busy', message ? 'true' : 'false');
}

function listErrorMessage(err) {
  if (err instanceof TypeError) return '请检查网络连接后重试。';
  if (err && err.status === 404) return '找不到请求的内容，请返回总索引确认。';
  return '暂时无法加载，请稍后重试。';
}

function makeRetryBlock(err, retryFn) {
  var wrap = document.createElement('div');
  wrap.className = 'empty-state';
  var alert = document.createElement('div');
  alert.setAttribute('role', 'alert');
  alert.innerHTML = '<h2>加载失败</h2><p>' + listErrorMessage(err) + '</p>';
  wrap.appendChild(alert);
  console.warn('List request failed:', err);
  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'retry-btn';
  btn.textContent = '重试';
  btn.addEventListener('click', function () { retryFn(); });
  wrap.appendChild(btn);
  return wrap;
}

function ensureSentinel() {
  var sentinel = document.getElementById('sentinel');
  if (sentinel) return sentinel;
  var container = document.getElementById('posts-container');
  if (!container || !container.parentNode) return null;
  sentinel = document.createElement('div');
  sentinel.id = 'sentinel';
  sentinel.style.height = '1px';
  container.parentNode.insertBefore(sentinel, container.nextSibling);
  return sentinel;
}

function removeSentinel() {
  var sentinel = document.getElementById('sentinel');
  if (sentinel && sentinel.parentNode) {
    sentinel.parentNode.removeChild(sentinel);
  }
}

function makeAbortController() {
  return typeof AbortController !== 'undefined' ? new AbortController() : null;
}

// ── Hashtag highlighting ─────────────────────────────────────
function highlightHashtags(text) {
  if (!text) return '<span class="no-description">（无描述）</span>';
  let out = text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
  out = out.replace(
    /(#[\w\u4e00-\u9fff\u3040-\u309f\u30a0-\u30ff\uac00-\ud7af]+)/g,
    '<span class="hashtag">$1</span>'
  );
  return out;
}

// ── Media grid ────────────────────────────────────────────────
function mediaGridClass(count) {
  if (count === 1) return 'cols-1';
  if (count === 2) return 'cols-2';
  if (count === 3) return 'cols-3';
  return 'cols-4';
}

function mediaRatioStyle(media) {
  if (!media) return '';
  var width = Number(media.width || media.video_width || 0);
  var height = Number(media.height || media.video_height || 0);
  var ratio = Number(media.aspect_ratio || media.ratio || 0);
  if (!(ratio > 0) && width > 0 && height > 0) ratio = width / height;
  if (!(ratio > 0) || ratio < 0.2 || ratio > 5) return '';
  return ' style="--media-ratio:' + Math.round(ratio * 10000) / 10000 + '"';
}

function mediaDimensionAttrs(media) {
  var width = Number(media && (media.width || media.video_width) || 0);
  var height = Number(media && (media.height || media.video_height) || 0);
  if (!Number.isInteger(width) || !Number.isInteger(height) || width < 1 || height < 1) return '';
  return ' width="' + width + '" height="' + height + '"';
}

function renderMediaGrid(media) {
  if (!media.length) return '';

  var lbItems = media.map(function (m) {
    var src = m.url || '';
    return { type: m.type, src: src };
  });
  var lbJSON = JSON.stringify(lbItems);

  var items = '';
  media.forEach(function (m, i) {
    var src = m.url || '';
    var escSrc = src.replace(/&/g, '&amp;').replace(/"/g, '&quot;');
    var escJSON = lbJSON.replace(/&/g, '&amp;').replace(/"/g, '&quot;');

    var ratioStyle = mediaRatioStyle(m);
    var dimensions = mediaDimensionAttrs(m);
    if (m.type === 'video') {
      items += '<div class="media-item"' + ratioStyle + '><video data-src="' + escSrc + '" loading="lazy" controls playsinline webkit-playsinline preload="metadata"' + dimensions + '></video></div>';
    } else {
      var thumbLabel = '查看图片 ' + (i + 1) + '/' + media.length;
      items += '<button type="button" class="media-item"' + ratioStyle + ' data-group="' + escJSON + '" data-idx="' + i +
        '" aria-label="' + thumbLabel + '" onclick="lbOpen(this); event.stopPropagation();">' +
        '<img data-src="' + escSrc + '" loading="lazy" decoding="async" alt=""></button>';
    }
  });

  return '<div class="media-grid ' + mediaGridClass(media.length) + '">' + items + '</div>';
}

// ── Post card (user page) ─────────────────────────────────────
function renderPostCard(post) {
  var time = escapeHTML(post.create_time_display || post.create_time || '');
  var typeLabel = escapeHTML(post.media_type_cn || '');
  var descHTML = highlightHashtags(post.desc);
  var gridHTML = renderMediaGrid(post.media);

  return '<div class="post-card">' +
    '<div class="post-header">' +
      '<span class="post-time">' + time + '</span>' +
      '<span class="post-type">' + typeLabel + '</span>' +
    '</div>' +
    '<div class="post-desc">' + descHTML + '</div>' +
    gridHTML +
  '</div>';
}

// ── Post card (feed page) — with user badge ──────────────────
function renderFeedPostCard(post) {
  var time = escapeHTML(post.create_time_display || post.create_time || '');
  var typeLabel = escapeHTML(post.media_type_cn || '');
  var nickname = escapeHTML(post.nickname || post.uid || '');
  var uid = post.uid || '';
  var descHTML = highlightHashtags(post.desc);
  var gridHTML = renderMediaGrid(post.media);

  return '<div class="post-card">' +
    '<div class="post-header post-header--feed">' +
      '<a class="post-user" href="/user/' + encodeURIComponent(uid) + '">@' + nickname + '</a>' +
      '<div class="post-meta-row">' +
        '<span class="post-time">' + time + '</span>' +
        '<span class="post-type">' + typeLabel + '</span>' +
      '</div>' +
    '</div>' +
    '<div class="post-desc">' + descHTML + '</div>' +
    gridHTML +
  '</div>';
}

// ═══════════════════════════════════════════════════════════════
// Index page
// ═══════════════════════════════════════════════════════════════

async function loadUsers() {
  var grid = document.getElementById('user-grid');
  var meta = document.getElementById('index-meta');
  grid.textContent = '';
  setListStatus('正在加载用户…', grid);
  try {
    var users = await fetchJSON('/api/users');
    if (!Array.isArray(users)) users = [];
    // 全量用户源只在此保存，搜索过滤不会覆盖它
    window._allUsers = users;
    meta.textContent = '共 ' + users.length + ' 位用户';
    if (!users.length) {
      grid.innerHTML = '<div class="empty-state"><h2>暂无存档</h2><p>未找到任何用户</p></div>';
      return;
    }
    filterUsers();
  } catch (err) {
    grid.innerHTML = '';
    grid.appendChild(makeRetryBlock(err, loadUsers));
  } finally {
    setListStatus('', grid);
  }
}

function renderUserCards(users) {
  var grid = document.getElementById('user-grid');
  grid.innerHTML = users.map(function (u) {
    var thumbHTML = u.first_thumb
      ? '<img data-src="' + u.first_thumb.replace(/&/g, '&amp;').replace(/"/g, '&quot;') + '" loading="lazy" decoding="async" alt="">'
      : escapeHTML((u.nickname || '?')[0]);
    return '<a class="user-card" href="/user/' + encodeURIComponent(u.uid) + '">' +
      '<div class="avatar">' + thumbHTML + '</div>' +
      '<div class="nickname">' + escapeHTML(u.nickname) + '</div>' +
      '<div class="meta">' +
        '<div class="meta-uid">UID: ' + escapeHTML(u.uid) + '</div>' +
        '<div class="meta-count">' + u.post_count + ' 条作品</div>' +
      '</div>' +
    '</a>';
  }).join('');
}

function filterUsers() {
  var all = window._allUsers;
  if (!Array.isArray(all)) return;
  var input = document.getElementById('search-input');
  var f = (input && input.value ? input.value : '').trim().toLowerCase();
  var matches = all.filter(function (u) {
    var nickname = (u.nickname || '').toLowerCase();
    var uid = u.uid == null ? '' : String(u.uid).toLowerCase();
    return nickname.indexOf(f) !== -1 || uid.indexOf(f) !== -1;
  });
  if (!all.length) return;
  document.getElementById('index-meta').textContent = f
    ? '找到 ' + matches.length + ' 位用户' : '共 ' + all.length + ' 位用户';
  if (!matches.length) {
    document.getElementById('user-grid').innerHTML = '<div class="empty-state"><h2>没有匹配的用户</h2><p>试试其他昵称或 UID</p></div>';
    return;
  }
  renderUserCards(matches);
  // 搜索重新渲染后重新启动懒加载
  initLazyLoad();
}

// ═══════════════════════════════════════════════════════════════
// User page (waterfall)
// ═══════════════════════════════════════════════════════════════

var waterfall = {
  uid: '',
  offset: 0,
  limit: 20,
  hasMore: true,
  loading: false,
  total: 0,
  orderAsc: false,
  generation: 0,
  controller: null,
  errorEl: null
};

var orderParam = function() {
  return waterfall.orderAsc ? '&order=asc' : '';
};

var waterfallObserver = null;

function toggleOrder() {
  waterfall.orderAsc = !waterfall.orderAsc;
  var btn = document.getElementById('order-trigger');
  if (btn) {
    btn.setAttribute('aria-pressed', String(waterfall.orderAsc));
  }
  // Reload from scratch
  loadUserPosts();
}

function clearWaterfallError() {
  if (waterfall.errorEl && waterfall.errorEl.parentNode) {
    waterfall.errorEl.parentNode.removeChild(waterfall.errorEl);
  }
  waterfall.errorEl = null;
}

function showWaterfallAppendError(err) {
  var container = document.getElementById('posts-container');
  if (!container) return;
  clearWaterfallError();
  var el = makeRetryBlock(err, appendUserPosts);
  container.appendChild(el);
  waterfall.errorEl = el;
}

async function loadUserPosts() {
  await loadUserPostsFrom(0);
}

async function loadUserPostsFrom(offset) {
  var uid = window.location.pathname.split('/user/')[1] || '';
  try { uid = decodeURIComponent(uid); } catch (e) {}
  var container = document.getElementById('posts-container');
  if (!uid) {
    pauseWaterfallObserver();
    if (container) container.innerHTML =
      '<div class="empty-state"><h2>未指定用户</h2></div>';
    return;
  }

  // 新列表请求：取消旧 observer/请求，递增 generation 使旧响应失效
  pauseWaterfallObserver();
  if (waterfall.controller) {
    try { waterfall.controller.abort(); } catch (e) {}
    waterfall.controller = null;
  }
  waterfall.generation += 1;
  var generation = waterfall.generation;
  var controller = makeAbortController();
  waterfall.controller = controller;

  waterfall.uid = uid;
  waterfall.offset = offset || 0;
  waterfall.hasMore = true;
  waterfall.loading = true;
  clearWaterfallError();
  cancelDateIndex();
  dateIndexItems = [];
  var dateTrigger = document.getElementById('date-trigger');
  closePanel(false);
  if (dateTrigger) dateTrigger.hidden = true;
  setListStatus('正在加载作品…', container);

  try {
    var data = await fetchJSON(
      '/api/users/' + encodeURIComponent(uid) +
      '?offset=' + waterfall.offset + '&limit=' + waterfall.limit + orderParam(),
      { signal: controller ? controller.signal : undefined }
    );
    if (generation !== waterfall.generation) return;

    setListStatus('', container);
    waterfall.hasMore = data.has_more;
    waterfall.total = data.total;

    // Update header
    document.title = data.nickname + ' - 抖音作品存档';
    document.getElementById('user-nickname').textContent = '@' + data.nickname;
    document.getElementById('user-uid').textContent = 'UID: ' + data.uid;
    document.getElementById('user-stats').textContent = '共 ' + data.total + ' 条作品';

    if (!container) return;
    if (!data.posts || !data.posts.length) {
      container.innerHTML = '<div class="empty-state"><h2>暂无作品</h2><p>该用户目录下未找到媒体文件</p></div>';
      waterfall.loading = false;
      restoreDateFocus = false;
      pauseWaterfallObserver();
      removeSentinel();
      return;
    }

    container.innerHTML = data.posts.map(renderPostCard).join('');
    // offset 仅在本页请求成功后推进
    waterfall.offset = (offset || 0) + data.posts.length;
    waterfall.loading = false;

    // 初始化懒加载，监控新渲染的 data-src 元素
    initLazyLoad();

    if (waterfall.hasMore) {
      setupWaterfall();
    } else {
      pauseWaterfallObserver();
      removeSentinel();
    }

    // 异步加载日期索引，不阻塞瀑布流
    loadDateIndex(uid);
  } catch (err) {
    if (generation !== waterfall.generation) return;
    waterfall.loading = false;
    setListStatus('', container);
    if (err && err.name === 'AbortError') return;
    restoreDateFocus = false;
    pauseWaterfallObserver();
    if (container) {
      var retry = makeRetryBlock(err, function () { loadUserPostsFrom(offset || 0); });
      container.insertBefore(retry, container.firstChild);
      waterfall.errorEl = retry;
    }
  }
}

function ensureWaterfallObserver() {
  if (waterfallObserver) return waterfallObserver;
  if (!('IntersectionObserver' in window)) return null;
  waterfallObserver = new IntersectionObserver(function (entries) {
    for (var i = 0; i < entries.length; i++) {
      if (entries[i].isIntersecting) {
        appendUserPosts();
        break;
      }
    }
  });
  return waterfallObserver;
}

function pauseWaterfallObserver() {
  if (waterfallObserver) waterfallObserver.disconnect();
}

function setupWaterfall() {
  var sentinel = ensureSentinel();
  if (!sentinel) return;
  var observer = ensureWaterfallObserver();
  if (!observer) return;
  // 单例：先清掉旧目标，再只观察当前 sentinel
  observer.disconnect();
  observer.observe(sentinel);
}

function appendUserPosts() {
  if (waterfall.loading || !waterfall.hasMore) return;
  var generation = waterfall.generation;
  if (waterfall.controller) {
    try { waterfall.controller.abort(); } catch (e) {}
  }
  var controller = makeAbortController();
  waterfall.controller = controller;
  waterfall.loading = true;
  clearWaterfallError();
  var container = document.getElementById('posts-container');
  setListStatus('正在加载更多作品…', container, true);

  var url = '/api/users/' + encodeURIComponent(waterfall.uid) +
    '?offset=' + waterfall.offset + '&limit=' + waterfall.limit + orderParam();

  fetchJSON(url, { signal: controller ? controller.signal : undefined })
    .then(function (data) {
      if (generation !== waterfall.generation) return;
      var posts = data && Array.isArray(data.posts) ? data.posts : [];
      waterfall.hasMore = data.has_more;
      setListStatus('', container);
      if (container) {
        container.insertAdjacentHTML('beforeend', posts.map(renderPostCard).join(''));
      }
      // offset 仅在请求成功后推进
      waterfall.offset += posts.length;
      waterfall.loading = false;

      if (container) observeLazy(container);

      if (!waterfall.hasMore || !posts.length) {
        pauseWaterfallObserver();
        removeSentinel();
      } else {
        setupWaterfall();
      }
    })
    .catch(function (err) {
      if (generation !== waterfall.generation) return;
      waterfall.loading = false;
      setListStatus('', container);
      if (err && err.name === 'AbortError') return;
      pauseWaterfallObserver();
      showWaterfallAppendError(err);
    });
}

// ── Date index & navigation ─────────────────────────────────────

var dateIndexItems = [];
var datePanelOpen = false;
var dateIndexController = null;
var dateIndexToken = 0;
var restoreDateFocus = false;

function cancelDateIndex() {
  dateIndexToken += 1;
  if (dateIndexController) {
    try { dateIndexController.abort(); } catch (e) {}
    dateIndexController = null;
  }
}

async function loadDateIndex(uid) {
  var generation = waterfall.generation;
  if (dateIndexController) {
    try { dateIndexController.abort(); } catch (e) {}
    dateIndexController = null;
  }
  var token = ++dateIndexToken;
  var controller = makeAbortController();
  dateIndexController = controller;
  try {
    var url = '/api/users/' + encodeURIComponent(uid) + '/date-index' +
      (waterfall.orderAsc ? '?order=asc' : '');
    var items = await fetchJSON(url, { signal: controller ? controller.signal : undefined });
    if (generation !== waterfall.generation || token !== dateIndexToken) return;
    if (!items || !items.length) {
      dateIndexItems = [];
      restoreDateFocus = false;
      return;
    }
    dateIndexItems = items;

    // Populate the panel
    renderDatePanel(groupByMonth(items));

    // Show trigger button
    var trigger = document.getElementById('date-trigger');
    if (trigger) {
      trigger.hidden = false;
      if (restoreDateFocus && trigger.getClientRects().length) {
        restoreDateFocus = false;
        try { trigger.focus(); } catch (e) {}
      }
    }
  } catch (err) {
    if (generation !== waterfall.generation || token !== dateIndexToken) return;
    if (err && err.name === 'AbortError') return;
    restoreDateFocus = false;
    console.warn('Date index load failed:', err);
  } finally {
    if (dateIndexController === controller) dateIndexController = null;
  }
}

function groupByMonth(items) {
  var groups = {};
  items.forEach(function (item) {
    var month = item.date.substring(0, 7);
    if (!groups[month]) groups[month] = [];
    groups[month].push(item);
  });
  var keys = Object.keys(groups).sort().reverse();
  return keys.map(function (k) {
    return { month: k, items: groups[k] };
  });
}

function renderDatePanel(monthGroups) {
  var panel = document.getElementById('date-panel');
  if (!panel) return;
  if (!monthGroups.length) return;

  var html = '';
  monthGroups.forEach(function (g) {
    var firstDate = g.items[0];
    var display = g.month.replace('-', '/');
    var total = g.items.reduce(function (s, it) { return s + it.count; }, 0);
    html += '<button type="button" class="dp-month" data-offset="' + firstDate.offset +
      '" title="' + display + ' · ' + total + '条">' +
      display + '<span class="dp-count">' + total + '</span></button>';
  });
  panel.innerHTML = html;

  // Click handler (native button already supports Enter/Space)
  panel.querySelectorAll('.dp-month').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var offset = parseInt(btn.getAttribute('data-offset'), 10) || 0;
      resetAndLoad(offset);
      closePanel();
    });
  });
}

function setDatePanelVisibility(open) {
  var panel = document.getElementById('date-panel');
  var trigger = document.getElementById('date-trigger');
  if (!panel) return;
  datePanelOpen = open;
  panel.hidden = !open;
  panel.inert = !open;
  if (trigger) {
    trigger.setAttribute('aria-expanded', open ? 'true' : 'false');
  }
}

function toggleDatePanel() {
  var panel = document.getElementById('date-panel');
  if (!panel) return;
  if (datePanelOpen) {
    closePanel();
    return;
  }
  setDatePanelVisibility(true);
  var first = panel.querySelector('.dp-month');
  if (first) {
    try { first.focus(); } catch (e) {}
  }
}

function closePanel(restoreFocus) {
  if (!datePanelOpen) return;
  var trigger = document.getElementById('date-trigger');
  setDatePanelVisibility(false);
  if (restoreFocus === false) return;
  if (trigger && !trigger.hidden) {
    try { trigger.focus(); } catch (e) {}
  } else {
    // 月份跳转后触发按钮会短暂隐藏，待日期索引重新加载后再归还焦点
    restoreDateFocus = true;
  }
}

document.addEventListener('keydown', function (e) {
  if (e.key !== 'Escape' || !datePanelOpen) return;
  if (document.querySelector('dialog[open]')) return;
  closePanel();
});

function resetAndLoad(offset) {
  restoreDateFocus = true;
  loadUserPostsFrom(offset);
}

// ═══════════════════════════════════════════════════════════════
// Feed pages (random / timeline) — shared waterfall logic
// ═══════════════════════════════════════════════════════════════

var feed = {
  apiPath: '',
  offset: 0,
  limit: 20,
  hasMore: true,
  loading: false,
  total: 0,
  generation: 0,
  controller: null,
  errorEl: null
};

var feedObserver = null;

function clearFeedError() {
  if (feed.errorEl && feed.errorEl.parentNode) {
    feed.errorEl.parentNode.removeChild(feed.errorEl);
  }
  feed.errorEl = null;
}

function showFeedAppendError(err) {
  var container = document.getElementById('posts-container');
  if (!container) return;
  clearFeedError();
  var el = makeRetryBlock(err, appendFeedPosts);
  container.appendChild(el);
  feed.errorEl = el;
}

// Generic feed initial loader
async function loadFeed(apiPath, extraQuery) {
  pauseFeedObserver();
  if (feed.controller) {
    try { feed.controller.abort(); } catch (e) {}
    feed.controller = null;
  }
  feed.generation += 1;
  var generation = feed.generation;
  var controller = makeAbortController();
  feed.controller = controller;

  feed.apiPath = apiPath;
  feed.offset = 0;
  feed.hasMore = true;
  feed.loading = true;
  clearFeedError();
  var container = document.getElementById('posts-container');
  setListStatus('正在加载作品…', container);

  var qs = '?limit=' + feed.limit + (extraQuery || '');
  if (apiPath === '/api/timeline') qs += '&offset=0';

  try {
    var data = await fetchJSON(apiPath + qs, { signal: controller ? controller.signal : undefined });
    if (generation !== feed.generation) return;
    setListStatus('', container);
    feed.hasMore = data.has_more;
    feed.total = data.total;
    feed.offset = data.posts ? data.posts.length : 0;

    // Update stats
    var statsEl = document.getElementById('feed-stats');
    if (statsEl) {
      statsEl.textContent = '共 ' + data.total + ' 条作品';
    }

    if (!container) return;
    if (!data.posts || !data.posts.length) {
      container.innerHTML = '<div class="empty-state"><h2>暂无作品</h2><p>未找到任何媒体文件</p></div>';
      feed.loading = false;
      pauseFeedObserver();
      removeSentinel();
      return;
    }

    container.innerHTML = data.posts.map(renderFeedPostCard).join('');
    feed.loading = false;
    initLazyLoad();
    if (feed.hasMore) {
      setupFeedWaterfall();
    } else {
      pauseFeedObserver();
      removeSentinel();
    }
  } catch (err) {
    if (generation !== feed.generation) return;
    feed.loading = false;
    setListStatus('', container);
    if (err && err.name === 'AbortError') return;
    pauseFeedObserver();
    if (container) {
      container.innerHTML = '';
      container.appendChild(makeRetryBlock(err, function () {
        loadFeed(apiPath, extraQuery);
      }));
    }
  }
}

function loadRandomPosts() {
  loadFeed('/api/random');
}

function loadTimelinePosts() {
  loadFeed('/api/timeline');
}

function ensureFeedObserver() {
  if (feedObserver) return feedObserver;
  if (!('IntersectionObserver' in window)) return null;
  feedObserver = new IntersectionObserver(function (entries) {
    for (var i = 0; i < entries.length; i++) {
      if (entries[i].isIntersecting) {
        appendFeedPosts();
        break;
      }
    }
  });
  return feedObserver;
}

function pauseFeedObserver() {
  if (feedObserver) feedObserver.disconnect();
}

function setupFeedWaterfall() {
  var sentinel = ensureSentinel();
  if (!sentinel) return;
  var observer = ensureFeedObserver();
  if (!observer) return;
  // 单例：先清掉旧目标，再只观察当前 sentinel
  observer.disconnect();
  observer.observe(sentinel);
}

function appendFeedPosts() {
  if (feed.loading || !feed.hasMore) return;
  var generation = feed.generation;
  if (feed.controller) {
    try { feed.controller.abort(); } catch (e) {}
  }
  var controller = makeAbortController();
  feed.controller = controller;
  feed.loading = true;
  clearFeedError();
  var container = document.getElementById('posts-container');
  setListStatus('正在加载更多作品…', container, true);

  var qs;
  if (feed.apiPath === '/api/random') {
    // Random: no offset, each batch is a fresh random set
    qs = '?limit=' + feed.limit;
  } else {
    // Timeline: standard offset pagination
    qs = '?offset=' + feed.offset + '&limit=' + feed.limit;
  }

  fetchJSON(feed.apiPath + qs, { signal: controller ? controller.signal : undefined })
    .then(function (data) {
      if (generation !== feed.generation) return;
      var posts = data && Array.isArray(data.posts) ? data.posts : [];
      feed.hasMore = data.has_more;
      setListStatus('', container);
      if (container) {
        container.insertAdjacentHTML('beforeend', posts.map(renderFeedPostCard).join(''));
      }
      // offset 仅在请求成功后推进
      feed.offset += posts.length;
      feed.loading = false;

      if (container) observeLazy(container);

      if (!feed.hasMore || !posts.length) {
        pauseFeedObserver();
        removeSentinel();
      } else {
        setupFeedWaterfall();
      }
    })
    .catch(function (err) {
      if (generation !== feed.generation) return;
      feed.loading = false;
      setListStatus('', container);
      if (err && err.name === 'AbortError') return;
      pauseFeedObserver();
      showFeedAppendError(err);
    });
}
