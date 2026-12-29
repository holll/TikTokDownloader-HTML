/* ── Reel 模式：仿抖音全屏上下滑动刷内容 ──────────────────────
   依赖 app.js 中的全局函数：fetchJSON、escapeHTML、highlightHashtags
   ──────────────────────────────────────────────────────────── */
(function () {
  'use strict';

  var REEL_LIMIT = 10;
  var MAX_SLIDES = 24;

  // ── 状态 ──────────────────────────────────────────────────────
  var reelPosts = [];
  var reelLoading = false;
  var reelExhausted = false;
  var reelErrored = false;
  var reelMuted = true;
  var autoAdvanceEnabled = true;
  var settingsBtn = null;
  var settingsPanel = null;
  var settingsCloseBtn = null;
  var autoplayToggle = null;
  var mutedToggle = null;
  var settingsBackground = null;
  var settingsFallback = false;
  var settingsBackdropPressed = false;
  var reelSettingsKey = 'tiktok-reel-settings-v1';
  var reelObserver = null;
  var reelGeneration = 0;
  var reelAbort = null;
  var reelFeedOffset = 0;
  var activeSlide = null;
  var statusEl = null;
  var reelFallbackScroll = null;
  var reelFallbackRaf = 0;
  var reelOpener = null;
  var reelBodyOverflow = '';
  var viewportResizeTimer = 0;
  var viewportResizeRaf = 0;
  var scheduleReelVideoFit = null;
  var reelGestureBound = false;
  var reelGesture = null;
  var pausedByUser = null;
  var lastTap = null;
  var localFeed = null;
  var localAvatars = new Map();
  var localTitle = '';
  var galleryTargets = new WeakMap();
  var reelScrollTimer = 0;
  var reelScrolling = false;
  var reelAutoScroll = null;
  var reelSettleBound = false;
  var wasHidden = false;
  var pendingAutoAdvance = null;
  var reelStartPost = null;
  var routeReturnInProgress = false;
  var startPostStorageKey = 'reel-start-post-v1';

  // 作者主页状态：面板与 Reel 共用同一层，关闭后保留 Reel 会话。
  var PROFILE_PAGE = 18;
  var profileEntryUid = '';
  var profileState = null;
  var profileGeneration = 0;
  var profileOpen = false;
  var profileRevealing = false;
  var profileClosing = false;
  var profileOpener = null;
  var profileHideTimer = 0;
  var profileEventsBound = false;
  var overlayProfileLabel = '';

  // ── DOM 引用（页面加载后缓存） ──────────────────────────────────
  var overlay, container;
  var profileEl, profileScrollEl, profileCoverEl, profileBackBtn, profileAvatarEl,
      profileNameEl, profileIdEl, profileWorksCountEl, profileStatusEl,
      profileGridEl, profileSentinelEl, profileMoreEl = null, profileEndEl;
  var profileObserver = null;
  var profileScrollTimer = 0;
  var profileSupportsScrollEnd = false;

  function loadReelSettings() {
    try {
      var saved = JSON.parse(localStorage.getItem(reelSettingsKey) || '{}');
      if (typeof saved.autoAdvance === 'boolean') autoAdvanceEnabled = saved.autoAdvance;
      if (typeof saved.muted === 'boolean') reelMuted = saved.muted;
    } catch (err) {}
  }

  function saveReelSettings() {
    try {
      localStorage.setItem(reelSettingsKey, JSON.stringify({ autoAdvance: autoAdvanceEnabled, muted: reelMuted }));
    } catch (err) {}
  }

  function setAutoAdvance(enabled) {
    autoAdvanceEnabled = enabled;
    if (!enabled) pendingAutoAdvance = null;

    var activeVideo = activeSlide && activeSlide._reelVideo;
    var shouldReplay = !enabled && activeVideo && activeVideo.ended && isReelOpen() &&
      !document.hidden && !profileOpen && !profileRevealing && !profileClosing;
    forEachReelVideo(function (video) { video.loop = !enabled; });
    // The video may already have ended while the next page was loading.
    if (shouldReplay) {
      activeVideo.currentTime = 0;
      playSlideVideo(activeSlide);
    }
    saveReelSettings();
  }

  function syncSettingsUI() {
    if (autoplayToggle) autoplayToggle.checked = autoAdvanceEnabled;
    if (mutedToggle) mutedToggle.checked = reelMuted;
  }

  function settingsAreOpen() {
    return !!settingsPanel && settingsPanel.hasAttribute('open');
  }

  function finishSettingsClose() {
    settingsBackdropPressed = false;
    if (settingsBackground) {
      settingsBackground.forEach(function (state) {
        setInert(state.el, state.inert);
        if (state.hidden === null) state.el.removeAttribute('aria-hidden');
        else state.el.setAttribute('aria-hidden', state.hidden);
      });
      settingsBackground = null;
    }
    if (settingsBtn) {
      settingsBtn.setAttribute('aria-expanded', 'false');
      if (isReelOpen() && document.activeElement !== settingsBtn) settingsBtn.focus({ preventScroll: true });
    }
  }

  function closeSettings() {
    if (!settingsAreOpen()) return;
    if (settingsFallback) settingsPanel.removeAttribute('open');
    else settingsPanel.close();
    finishSettingsClose();
  }

  function openSettings() {
    if (!settingsPanel || !isReelOpen() || settingsAreOpen()) return;
    if (settingsBackground) finishSettingsClose();
    syncSettingsUI();
    settingsBtn.focus({ preventScroll: true });
    settingsFallback = typeof settingsPanel.showModal !== 'function' || typeof settingsPanel.close !== 'function';
    if (settingsFallback) {
      settingsPanel.setAttribute('role', 'dialog');
      settingsPanel.setAttribute('aria-modal', 'true');
      settingsPanel.setAttribute('open', '');
      settingsCloseBtn.focus({ preventScroll: true });
    } else {
      settingsPanel.showModal();
    }
    // Some WebKit versions still focus underlying controls in nested dialogs.
    settingsBackground = [];
    for (var i = 0; i < overlay.children.length; i++) {
      var el = overlay.children[i];
      if (el === settingsPanel) continue;
      settingsBackground.push({ el: el, inert: el.hasAttribute('inert'), hidden: el.getAttribute('aria-hidden') });
      setInert(el, true);
      el.setAttribute('aria-hidden', 'true');
    }
    settingsBtn.setAttribute('aria-expanded', 'true');
  }

  function handleSettingsKeydown(e) {
    if (!settingsFallback || !settingsAreOpen()) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); closeSettings(); return; }
    if (e.key !== 'Tab') return;
    var focusables = settingsPanel.querySelectorAll('button:not([disabled]), input:not([disabled])');
    if (!focusables.length) return;
    var first = focusables[0], last = focusables[focusables.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  }

  function initDOMRefs() {
    overlay   = document.getElementById('reel-overlay');
    container = document.getElementById('reel-container');
    var viewParams = new URLSearchParams(location.search);
    var view = viewParams.get('view');
    var channels = overlay.querySelector('.reel-channels');
    if (location.pathname === '/' && (view === 'liked' || view === 'saved')) {
      localFeed = ReelControls.collection(view);
      localTitle = view === 'liked' ? '喜欢' : '收藏';
      document.title = '我的' + localTitle + ' · 抖音作品存档';
      channels.textContent = '我的' + localTitle;
      overlay.querySelectorAll('.tab-item').forEach(function (tab) {
        var selected = new URLSearchParams(tab.search).get('view') === view;
        tab.classList.toggle('active', selected);
        if (selected) tab.setAttribute('aria-current', 'page');
        else tab.removeAttribute('aria-current');
      });
    } else if (reelFeedMode() === 'user') {
      channels.textContent = '作者作品';
    } else {
      channels.children[reelFeedMode() === 'random' ? 1 : 0].setAttribute('aria-current', 'page');
    }
    settingsBtn = document.getElementById('reel-settings-btn');
    settingsPanel = document.getElementById('reel-settings-panel');
    settingsCloseBtn = document.getElementById('reel-settings-close');
    autoplayToggle = document.getElementById('reel-autoplay-toggle');
    mutedToggle = document.getElementById('reel-muted-toggle');
    loadReelSettings();
    syncSettingsUI();

    profileEl           = document.getElementById('reel-profile');
    profileScrollEl     = document.getElementById('reel-profile-scroll');
    profileCoverEl      = document.getElementById('reel-profile-cover');
    profileBackBtn      = document.getElementById('reel-profile-back');
    profileAvatarEl     = document.getElementById('reel-profile-avatar');
    profileNameEl       = document.getElementById('reel-profile-name');
    profileIdEl         = document.getElementById('reel-profile-id');
    profileWorksCountEl = document.getElementById('reel-profile-works-count');
    profileStatusEl     = document.getElementById('reel-profile-status');
    profileGridEl       = document.getElementById('reel-profile-grid');
    profileSentinelEl   = document.getElementById('reel-profile-sentinel');
    profileEndEl        = document.getElementById('reel-profile-end');
    if (overlay) {
      overlayProfileLabel = overlay.getAttribute('aria-label') || 'Reel 全屏浏览';
    }
    bindProfileInfiniteScroll();
    if (profileScrollEl) {
      profileSupportsScrollEnd = 'onscrollend' in profileScrollEl;
      profileScrollEl.addEventListener('scroll', onProfileScroll, { passive: true });
      if (profileSupportsScrollEnd) profileScrollEl.addEventListener('scrollend', function () { onProfileScroll(true); }, { passive: true });
    }
  }

  function classifySwipe(start, current, threshold) {
    var dx = current.x - start.x;
    var dy = current.y - start.y;
    var limit = threshold || 8;
    if (Math.abs(dx) < limit && Math.abs(dy) < limit) return null;
    if (Math.abs(dx) > Math.abs(dy) * 1.15) return 'horizontal';
    if (Math.abs(dy) > Math.abs(dx) * 1.15) return 'vertical';
    return null;
  }

  function supportsNativeDialog() {
    return !!overlay && typeof overlay.showModal === 'function' && typeof overlay.close === 'function';
  }

  function isReelOpen() {
    return !!overlay && (overlay.open === true || overlay.classList.contains('active'));
  }

  function validLocalMediaURL(value, uid) {
    if (typeof value !== 'string' || !value) return false;
    var prefix = '/media/' + uid + '/';
    try {
      var parsed = new URL(value, window.location.href);
      return parsed.origin === window.location.origin && parsed.pathname.indexOf(prefix) === 0;
    } catch (err) {
      return false;
    }
  }

  function validStartPost(post, uid) {
    return !!(post && String(post.uid || uid) === String(uid) && Array.isArray(post.media) && post.media.length &&
      post.media.every(function (media) {
        return media && (media.type === 'image' || media.type === 'video') && validLocalMediaURL(media.url, uid) &&
          ['poster', 'poster_url', 'thumbnail'].every(function (field) {
            return !media[field] || validLocalMediaURL(media[field], uid);
          });
      }));
  }

  function consumeStartPost(uid) {
    if (new URLSearchParams(window.location.search).get('view') !== 'reel') return null;
    var raw = null;
    try {
      raw = sessionStorage.getItem(startPostStorageKey);
      sessionStorage.removeItem(startPostStorageKey);
    } catch (err) {
      return null;
    }
    if (!raw) return null;
    try {
      var payload = JSON.parse(raw);
      var post = payload && payload.post;
      if (!validStartPost(post, uid)) return null;
      delete post.avatar_url; // Wait for the current profile instead of trusting a stored URL.
      return post;
    } catch (err) {
      return null;
    }
  }

  function postKey(post) {
    if (!post) return '';
    return String(post.uid || '') + ':' + String(post.aweme_id || (post.media && post.media[0] && post.media[0].url) || '');
  }

  function appendUniquePosts(posts) {
    var seen = new Set(reelPosts.map(postKey));
    var unique = [];
    (posts || []).forEach(function (post) {
      var key = postKey(post);
      if (!key || seen.has(key)) return;
      seen.add(key);
      unique.push(post);
    });
    reelPosts = reelPosts.concat(unique);
    return unique;
  }
  function syncReelAvatars(avatars) {
    container.querySelectorAll('.reel-avatar[data-avatar-uid]').forEach(function (button) {
      var uid = button.dataset.avatarUid;
      if (avatars.has(uid)) {
        renderUserAvatar(button, button.textContent, uid, avatars.get(uid), { lazy: true, lowPriority: true });
      }
    });
  }

  function loadLocalFeedAvatars() {
    if (!localFeed || !localFeed.length) return;
    var generation = reelGeneration;
    var controller = typeof AbortController === 'function' ? new AbortController() : null;
    reelAbort = controller;
    fetchJSON('/api/users', controller ? { signal: controller.signal } : undefined).then(function (users) {
      if (generation !== reelGeneration || !Array.isArray(users)) return;
      // Older saved works have no avatar; always take it from the current archive.
      localAvatars = new Map(users.filter(Boolean).map(function (user) { return [user.uid, user.avatar_url]; }));
      syncReelAvatars(localAvatars);
    }).catch(function () {
      // Avatar metadata must not prevent local works from playing.
    }).finally(function () {
      if (reelAbort === controller) reelAbort = null;
    });
  }

  // 桌面布局有自己的大屏界面；移动端保留自动全屏与左滑主页手势。
  function isDesktopLayout() {
    return !!(window.matchMedia && window.matchMedia('(min-width: 1024px)').matches);
  }

  // 首页/时间线走时间流，推荐页走随机流，用户页读取当前 URL 的用户作品。
  function reelFeedMode() {
    var mode = overlay && overlay.getAttribute('data-reel-feed');
    if (mode === 'timeline' || mode === 'user') return mode;
    return 'random';
  }

  function reelUserId() {
    if (!overlay || reelFeedMode() !== 'user') return '';
    var match = window.location.pathname.match(/^\/user\/([^/]+)/);
    if (!match) return '';
    try { return decodeURIComponent(match[1]); } catch (err) { return match[1]; }
  }

  function restoreReelFocus() {
    if (reelOpener && reelOpener.isConnected) {
      try { reelOpener.focus({ preventScroll: true }); } catch (err) { try { reelOpener.focus(); } catch (ignored) {} }
    }
    reelOpener = null;
  }

  // ── 作者主页面板 ──────────────────────────────────────────────
  function authorName(post) {
    if (!post) return '作者';
    return post.nickname || post.uid || '作者';
  }

  function postForSlide(slide) {
    if (!slide || !slide.dataset) return null;
    var idx = Number(slide.dataset.idx);
    if (!isFinite(idx) || idx < 0) return null;
    return reelPosts[idx] || null;
  }

  function focusProfileBack() {
    if (!profileBackBtn) return;
    try { profileBackBtn.focus({ preventScroll: true }); }
    catch (err) { try { profileBackBtn.focus(); } catch (ignored) {} }
  }

  function setInert(el, value) {
    if (!el) return;
    if ('inert' in el) el.inert = !!value;
    if (value) el.setAttribute('inert', '');
    else el.removeAttribute('inert');
  }

  function profileWidth() {
    return (profileEl && profileEl.clientWidth) || window.innerWidth || 1;
  }

  function setProfileOffset(offset) {
    if (!profileEl) return;
    var width = profileWidth();
    var x = Math.max(0, Math.min(width, offset));
    profileEl.style.transform = 'translateX(' + x + 'px)';
  }

  function clearProfileHideTimer() {
    if (profileHideTimer) {
      clearTimeout(profileHideTimer);
      profileHideTimer = 0;
    }
  }

  function setOverlayProfileLabel(open) {
    if (!overlay) return;
    if (!open) {
      overlay.setAttribute('aria-label', overlayProfileLabel || 'Reel 全屏浏览');
      return;
    }
    var name = profileNameEl && profileNameEl.textContent ? profileNameEl.textContent.trim() : '';
    overlay.setAttribute('aria-label', (name || '作者') + ' 的主页');
  }

  function syncAuthorTabStops() {
    if (!container) return;
    var engaged = profileOpen || profileRevealing || profileClosing;
    var buttons = container.querySelectorAll('.reel-author-btn, .reel-actions button, .reel-progress input');
    for (var i = 0; i < buttons.length; i++) {
      var button = buttons[i];
      var slide = button.closest ? button.closest('.reel-slide') : null;
      button.tabIndex = (!engaged && slide && slide === activeSlide) ? 0 : -1;
    }
  }

  function setReelPlaybackTabStops(disabled) {
    if (!container) return;
    var buttons = container.querySelectorAll('.reel-playback-btn');
    for (var i = 0; i < buttons.length; i++) {
      var button = buttons[i];
      if (disabled) {
        if (!button.hasAttribute('data-profile-tab')) {
          button.setAttribute('data-profile-tab', button.getAttribute('tabindex') || '');
        }
        button.tabIndex = -1;
      } else if (button.hasAttribute('data-profile-tab')) {
        var previous = button.getAttribute('data-profile-tab');
        button.removeAttribute('data-profile-tab');
        if (previous) button.setAttribute('tabindex', previous);
        else button.removeAttribute('tabindex');
      }
    }
  }

  function setReelBackgroundInert(inert) {
    if (container) {
      if (inert) container.setAttribute('aria-hidden', 'true');
      else container.removeAttribute('aria-hidden');
      setInert(container, inert);
      setReelPlaybackTabStops(inert);
    }
    syncAuthorTabStops();
  }

  function clearProfileImages(root) {
    if (!root) return;
    var images = root.querySelectorAll('img[src]');
    for (var i = 0; i < images.length; i++) images[i].removeAttribute('src');
    if (typeof root.replaceChildren === 'function') root.replaceChildren();
    else root.textContent = '';
  }

  function releaseProfileCover() {
    clearProfileImages(profileCoverEl);
  }

  function clearProfileGrid() {
    clearProfileImages(profileGridEl);
  }

  function abortProfileFetch() {
    if (!profileState || !profileState.controller) return;
    try { profileState.controller.abort(); } catch (err) {}
    profileState.controller = null;
  }

  function bindProfileInfiniteScroll() {
    if (!profileScrollEl || !profileSentinelEl || profileObserver || typeof IntersectionObserver !== 'function') return;
    profileObserver = new IntersectionObserver(function (entries) {
      for (var i = 0; i < entries.length; i++) {
        if (entries[i].isIntersecting && profileState && profileState.hasMore) {
          scheduleProfileLoad();
          break;
        }
      }
    }, { root: profileScrollEl, rootMargin: '480px 0px', threshold: 0.01 });
    profileObserver.observe(profileSentinelEl);
  }

  function unbindProfileInfiniteScroll() {
    if (!profileObserver) return;
    profileObserver.disconnect();
    profileObserver = null;
  }

  function syncProfileMediaWindow() {
    if (!profileScrollEl || !profileGridEl) return;
    var rootRect = profileScrollEl.getBoundingClientRect();
    var keepDistance = Math.max(1, profileScrollEl.clientHeight || window.innerHeight || 1) * 3;
    var media = profileGridEl.querySelectorAll('[data-profile-src]');
    // Read tile boxes before changing any media attributes. Offscreen tile
    // contents may be skipped by content-visibility, but the tile has a box.
    var near = [];
    for (var i = 0; i < media.length; i++) {
      var rect = media[i].parentElement.getBoundingClientRect();
      near.push(rect.bottom >= rootRect.top - keepDistance && rect.top <= rootRect.bottom + keepDistance);
    }
    for (var j = 0; j < media.length; j++) {
      var el = media[j];
      var src = el.getAttribute('src');
      if (!near[j] && src) {
        el.removeAttribute('src');
      } else if (near[j] && !src) {
        el.setAttribute('src', el.dataset.profileSrc);
      }
    }
  }

  function scheduleProfileLoad() {
    if (profileSupportsScrollEnd) return;
    if (profileScrollTimer) clearTimeout(profileScrollTimer);
    profileScrollTimer = setTimeout(function () {
      profileScrollTimer = 0;
      onProfileScroll(true);
    }, 120);
  }

  function onProfileScroll(force) {
    if (!profileScrollEl || !profileState) return;
    if (force !== true) {
      scheduleProfileLoad();
      return;
    }
    syncProfileMediaWindow();
    if (!profileSentinelEl || !profileState.hasMore) return;
    var distance = profileSentinelEl.getBoundingClientRect().top - profileScrollEl.getBoundingClientRect().bottom;
    if (distance < 480) loadProfilePage();
  }

  function resetProfileData() {
    abortProfileFetch();
    if (profileScrollTimer) { clearTimeout(profileScrollTimer); profileScrollTimer = 0; }
    profileGeneration++;
    profileState = null;
    clearProfileGrid();
    releaseProfileCover();
    if (profileStatusEl) {
      profileStatusEl.hidden = true;
      profileStatusEl.textContent = '';
      profileStatusEl.className = 'reel-profile-status';
      profileStatusEl.setAttribute('role', 'status');
    }
    if (profileMoreEl) {
      profileMoreEl.hidden = true;
      profileMoreEl.disabled = false;
      profileMoreEl.textContent = '加载更多作品';
    }
    if (profileEndEl) profileEndEl.hidden = true;
    if (profileGridEl) profileGridEl.removeAttribute('aria-busy');
    if (profileWorksCountEl) profileWorksCountEl.textContent = '--';
    if (profileNameEl) profileNameEl.textContent = '作者主页';
    if (profileIdEl) profileIdEl.textContent = '';
    if (profileAvatarEl) profileAvatarEl.textContent = '';
    renderProfileDetails(null);
    if (profileScrollEl) profileScrollEl.scrollTop = 0;
  }

  function setProfileCover(post) {
    if (!profileCoverEl || !post) return;
    releaseProfileCover();
    var media = post.media || [];
    var first = null;
    for (var i = 0; i < media.length; i++) {
      if (media[i] && media[i].url) { first = media[i]; break; }
    }
    if (!first) return;

    var coverSrc = first.poster || first.poster_url || first.thumbnail || '';
    if (first.type === 'video') {
      if (!coverSrc) return;
      var videoPoster = document.createElement('img');
      videoPoster.src = coverSrc;
      videoPoster.alt = '';
      videoPoster.decoding = 'async';
      videoPoster.draggable = false;
      videoPoster.setAttribute('aria-hidden', 'true');
      profileCoverEl.appendChild(videoPoster);
      return;
    }

    var img = document.createElement('img');
    img.src = coverSrc || first.url;
    img.alt = '';
    img.decoding = 'async';
    img.draggable = false;
    img.setAttribute('aria-hidden', 'true');
    profileCoverEl.appendChild(img);
  }

  function prepareProfile(post) {
    if (!profileEl || !post) return null;
    resetProfileData();
    var name = authorName(post);
    var uid = post.uid || '';
    if (profileNameEl) profileNameEl.textContent = name;
    if (profileIdEl) profileIdEl.textContent = uid ? 'UID: ' + uid : '';
    if (profileAvatarEl) renderUserAvatar(profileAvatarEl, name, uid);
    if (profileWorksCountEl) profileWorksCountEl.textContent = '--';
    var worksLink = profileEl.querySelector('.reel-profile-play');
    if (worksLink) worksLink.remove();
    if (uid && (uid !== reelUserId() || profileEntryUid)) {
      worksLink = document.createElement('a');
      worksLink.className = 'reel-profile-play';
      worksLink.href = '/user/' + encodeURIComponent(uid);
      worksLink.textContent = '播放全部';
      profileEl.querySelector('.reel-profile-works-head').appendChild(worksLink);
    }
    setProfileCover(post);
    if (profileScrollEl) profileScrollEl.scrollTop = 0;

    if (!uid) {
      if (profileStatusEl) {
        profileStatusEl.hidden = false;
        profileStatusEl.className = 'reel-profile-status reel-profile-status--error';
        profileStatusEl.setAttribute('role', 'alert');
        profileStatusEl.textContent = '作者信息不完整，无法打开主页。';
      }
      return null;
    }

    profileState = {
      uid: uid,
      offset: 0,
      loading: false,
      hasMore: false,
      total: null,
      loaded: 0,
      generation: profileGeneration,
      controller: null,
      error: null
    };
    loadProfilePage();
    return profileState;
  }

  function updateProfileLoadingUI(state) {
    if (!state) return;
    if (profileGridEl) {
      if (state.loading) profileGridEl.setAttribute('aria-busy', 'true');
      else profileGridEl.removeAttribute('aria-busy');
    }

    if (state.loading) {
      if (profileStatusEl) {
        profileStatusEl.hidden = false;
        profileStatusEl.className = 'reel-profile-status';
        profileStatusEl.setAttribute('role', 'status');
        profileStatusEl.textContent = state.loaded > 0 ? '正在加载更多作品…' : '正在加载作品…';
      }
      if (profileMoreEl) {
        if (state.loaded > 0) {
          profileMoreEl.hidden = false;
          profileMoreEl.disabled = true;
          profileMoreEl.textContent = '加载中…';
        } else {
          profileMoreEl.hidden = true;
        }
      }
      if (profileEndEl) profileEndEl.hidden = true;
      return;
    }

    if (state.error) {
      if (profileStatusEl) {
        profileStatusEl.hidden = false;
        profileStatusEl.className = 'reel-profile-status reel-profile-status--error';
        profileStatusEl.setAttribute('role', 'alert');
        profileStatusEl.textContent = '加载失败：' + listErrorMessage(state.error);
      }
      if (profileMoreEl) {
        profileMoreEl.hidden = false;
        profileMoreEl.disabled = false;
        profileMoreEl.textContent = '重试';
      }
      if (profileEndEl) profileEndEl.hidden = true;
      return;
    }

    if (state.loaded === 0) {
      if (profileStatusEl) {
        profileStatusEl.hidden = false;
        profileStatusEl.className = 'reel-profile-status';
        profileStatusEl.setAttribute('role', 'status');
        profileStatusEl.textContent = '这个作者还没有可浏览的存档作品。';
      }
      if (profileMoreEl) {
        profileMoreEl.hidden = true;
        profileMoreEl.disabled = false;
        profileMoreEl.textContent = '加载更多作品';
      }
      if (profileEndEl) profileEndEl.hidden = true;
      return;
    }

    if (profileStatusEl) {
      profileStatusEl.hidden = true;
      profileStatusEl.className = 'reel-profile-status';
      profileStatusEl.setAttribute('role', 'status');
      profileStatusEl.textContent = '';
    }
    if (profileMoreEl) {
      profileMoreEl.hidden = !state.hasMore;
      profileMoreEl.disabled = false;
      profileMoreEl.textContent = '加载更多作品';
    }
    if (profileEndEl) profileEndEl.hidden = state.hasMore;
  }

  function renderProfileDetails(profile) {
    var stats = document.getElementById('reel-profile-stats');
    if (!stats) return;
    stats.querySelectorAll('[data-profile-count]').forEach(function (stat) { stat.remove(); });
    var details = stats.parentElement.querySelector('.reel-profile-details');
    if (details) details.remove();
    if (!profile) return;
    details = document.createElement('div');
    details.className = 'reel-profile-details';
    var counts = [['获赞', profile.total_favorited], ['关注', profile.following_count], ['粉丝', profile.follower_count]];
    counts.forEach(function (pair) {
      if (!Number.isSafeInteger(pair[1]) || pair[1] < 0) return;
      var stat = document.createElement('div');
      stat.className = 'reel-profile-stat';
      stat.dataset.profileCount = '';
      var value = document.createElement('span');
      value.className = 'reel-profile-stat-value';
      value.textContent = pair[1].toLocaleString('zh-CN');
      var label = document.createElement('span');
      label.className = 'reel-profile-stat-label';
      label.textContent = pair[0];
      stat.append(value, label);
      stats.appendChild(stat);
    });
    if (typeof profile.signature === 'string' && profile.signature.trim()) {
      var signature = document.createElement('p');
      signature.textContent = profile.signature;
      details.appendChild(signature);
    }
    if (details.childElementCount) stats.after(details);
  }

  function loadProfilePage() {
    var state = profileState;
    if (!state || state.loading) return;
    state.loading = true;
    state.error = null;
    updateProfileLoadingUI(state);

    var offset = state.offset;
    var generation = state.generation;
    var controller = null;
    if (typeof AbortController === 'function') {
      controller = new AbortController();
      state.controller = controller;
    }
    var options = controller ? { signal: controller.signal } : undefined;
    var url = '/api/users/' + encodeURIComponent(state.uid) +
      '?offset=' + offset + '&limit=' + PROFILE_PAGE + '&order=desc';

    fetchJSON(url, options).then(function (data) {
      if (profileState !== state || state.generation !== profileGeneration) return;
      var posts = data && Array.isArray(data.posts) ? data.posts : [];
      var profile = data && data.profile;
      var nickname = (profile && profile.nickname) || (data && data.nickname);
      if (nickname && profileNameEl) profileNameEl.textContent = nickname;
      if (profileIdEl && profile && profile.short_id) {
        profileIdEl.textContent = '抖音号：' + profile.short_id;
      }
      if (offset === 0) {
        if (profileAvatarEl) renderUserAvatar(profileAvatarEl, nickname, state.uid, profile && profile.avatar_url, { lowPriority: true });
        renderProfileDetails(profile);
        if (profileEntryUid) {
          if (posts.length) setProfileCover(posts[0]);
          document.title = (nickname || state.uid) + ' 的主页 · 抖音作品存档';
        }
      }
      if (data && typeof data.total === 'number' && isFinite(data.total)) state.total = data.total;
      state.offset = offset + posts.length;
      state.loaded += posts.length;
      state.hasMore = !!(data && data.has_more) && posts.length > 0;
      state.loading = false;
      state.controller = null;
      state.error = null;

      appendProfilePosts(posts);
      if (profileWorksCountEl) {
        profileWorksCountEl.textContent = state.total != null ? String(state.total) : String(state.loaded);
      }
      updateProfileLoadingUI(state);
      if (state.hasMore) {
        if (profileSupportsScrollEnd && profileScrollEl && profileScrollEl.scrollTop === 0) onProfileScroll(true);
        else onProfileScroll();
      }
      if (profileOpen || profileRevealing) setOverlayProfileLabel(true);
    }).catch(function (err) {
      if (profileState !== state || state.generation !== profileGeneration) return;
      if (err && err.name === 'AbortError') return;
      state.loading = false;
      state.controller = null;
      state.error = err || new Error('load failed');
      updateProfileLoadingUI(state);
      console.warn('[reel] profile fetch failed:', err);
    });
  }

  function appendProfilePosts(posts) {
    if (!profileGridEl || !posts || !posts.length) return;
    var frag = document.createDocumentFragment();
    for (var i = 0; i < posts.length; i++) {
      var tile = buildProfileTile(posts[i]);
      if (tile) frag.appendChild(tile);
    }
    profileGridEl.appendChild(frag);
    syncProfileMediaWindow();
  }

  function buildProfileTile(post) {
    if (!post) return null;
    var media = post.media || [];
    var first = null;
    var group = [];
    for (var i = 0; i < media.length; i++) {
      if (!media[i] || !media[i].url) continue;
      if (!first) first = media[i];
      group.push({ type: media[i].type || 'image', src: media[i].url });
    }
    if (!first || !group.length) return null;

    var tile = document.createElement('button');
    tile.type = 'button';
    tile.className = 'reel-profile-tile';
    tile.dataset.group = JSON.stringify(group);
    tile.dataset.idx = '0';

    var desc = post.desc ? String(post.desc).replace(/\s+/g, ' ').trim() : '';
    if (desc.length > 36) desc = desc.slice(0, 36) + '…';
    tile.setAttribute('aria-label', desc ? '作品：' + desc : '查看 ' + authorName(post) + ' 的作品');
    tile.addEventListener('click', function () {
      try {
        var startPost = { ...post };
        delete startPost.avatar_url;
        sessionStorage.setItem(startPostStorageKey, JSON.stringify({ post: startPost }));
      } catch (err) {}
      window.location.href = '/user/' + encodeURIComponent(post.uid) + '?view=reel';
    });

    var isVideo = first.type === 'video';
    var previewSrc = isVideo ? (first.poster || first.poster_url || first.thumbnail) : first.url;
    if (previewSrc) {
      var img = document.createElement('img');
      img.alt = '';
      img.decoding = 'async';
      img.draggable = false;
      img.dataset.profileSrc = previewSrc;
      img.setAttribute('aria-hidden', 'true');
      if (isVideo) img.addEventListener('error', function () {
        if (!img.hasAttribute('src')) return;
        tile.classList.add('reel-profile-tile--no-cover');
        img.remove();
      });
      tile.appendChild(img);
    } else if (isVideo) {
      // A video element can expose browser playback controls even without
      // controls or autoplay. The tile stays static until the user opens it.
      tile.classList.add('reel-profile-tile--no-cover');
    }

    if (group.length > 1 || isVideo) {
      var badge = document.createElement('span');
      badge.className = 'reel-profile-badge';
      badge.setAttribute('aria-hidden', 'true');
      if (group.length > 1) badge.textContent = '图集 ' + group.length;
      else badge.textContent = '视频';
      tile.appendChild(badge);
    }
    return tile;
  }

  function openProfile(post, opener) {
    if (!overlay || !profileEl || !isReelOpen()) return;
    if (!post || !post.uid) return;
    if (profileOpen || profileRevealing || profileClosing) return;

    clearProfileHideTimer();
    profileOpener = opener && opener.isConnected ? opener : null;
    profileOpen = true;
    profileClosing = false;
    profileRevealing = false;
    pauseAllVideos();
    prepareProfile(post);

    var desktop = isDesktopLayout();
    overlay.classList.add('reel-profile-open');
    profileEl.classList.add('reel-profile--visible');
    profileEl.classList.remove('reel-profile--dragging', 'reel-profile--open');
    if (desktop) {
      profileEl.style.transform = '';
    } else if (!profileEntryUid) {
      setProfileOffset(profileWidth());
    }
    profileEl.setAttribute('aria-hidden', 'true');
    setInert(profileEl, true);
    // 仅从 Reel 打开时播放进入过渡，直达链接的首屏直接展示主页。
    if (!profileEntryUid) profileEl.getBoundingClientRect();
    profileEl.classList.add('reel-profile--open');
    if (!desktop) profileEl.style.transform = 'translateX(0px)';
    profileEl.setAttribute('aria-hidden', 'false');
    setInert(profileEl, false);
    setOverlayProfileLabel(true);
    focusProfileBack();
    setReelBackgroundInert(true);
  }

  function closeProfile() {
    if (!profileOpen || profileClosing || !profileEl) return;
    profileClosing = true;
    if (profileEntryUid) {
      if (document.referrer.split('?')[0] === window.location.origin + '/following' && window.history.length > 1) {
        window.history.back();
      } else {
        window.location.replace('/following');
      }
      return;
    }
    profileEl.classList.remove('reel-profile--open', 'reel-profile--dragging');
    if (isDesktopLayout()) {
      profileEl.style.transform = '';
    } else {
      setProfileOffset(profileWidth());
    }
    clearProfileHideTimer();
    scheduleProfileFinish();
  }

  function scheduleProfileFinish() {
    clearProfileHideTimer();
    var delay = prefersReducedMotion() ? 0 : 320;
    profileHideTimer = setTimeout(function () {
      profileHideTimer = 0;
      finishProfileHide();
    }, delay);
  }

  function finishProfileHide() {
    if (!profileEl) return;
    if (!profileEl.classList.contains('reel-profile--visible')) return;
    if (profileRevealing) return;
    if (profileOpen && !profileClosing) return;
    clearProfileHideTimer();

    var wasOpen = profileOpen;
    var focusTarget = wasOpen ? profileOpener : null;
    profileOpen = false;
    profileRevealing = false;
    profileClosing = false;
    profileOpener = null;

    if (overlay) overlay.classList.remove('reel-profile-open');
    setOverlayProfileLabel(false);
    setReelBackgroundInert(false);
    if (!focusTarget && wasOpen && activeSlide) {
      focusTarget = activeSlide.querySelector('.reel-author-btn');
    }
    if (focusTarget && focusTarget.isConnected) {
      try { focusTarget.focus({ preventScroll: true }); }
      catch (err) { try { focusTarget.focus(); } catch (ignored) {} }
    }

    profileEl.classList.remove('reel-profile--visible', 'reel-profile--open', 'reel-profile--dragging');
    profileEl.style.transform = '';
    profileEl.setAttribute('aria-hidden', 'true');
    setInert(profileEl, true);
    resetProfileData();
    if (isReelOpen() && !document.hidden) resumeActiveSlide();
  }

  function resetProfileImmediate() {
    clearProfileHideTimer();
    if (profileEl) {
      profileEl.classList.remove('reel-profile--visible', 'reel-profile--open', 'reel-profile--dragging');
      profileEl.style.transform = '';
      profileEl.setAttribute('aria-hidden', 'true');
      setInert(profileEl, true);
    }
    profileOpen = false;
    profileRevealing = false;
    profileClosing = false;
    profileOpener = null;
    if (overlay) overlay.classList.remove('reel-profile-open');
    if (container) {
      container.removeAttribute('aria-hidden');
      setInert(container, false);
      setReelPlaybackTabStops(false);
    }
    syncAuthorTabStops();
    setOverlayProfileLabel(false);
    resetProfileData();
  }

  function canStartProfileReveal(gesture) {
    if (!gesture || !gesture.slide || !isReelOpen()) return false;
    if (isDesktopLayout()) return false;
    if (profileOpen || profileRevealing || profileClosing || reelScrolling) return false;
    var post = postForSlide(gesture.slide);
    if (!post || !post.uid) return false;
    if (gesture.track) {
      var length = gesture.track.children.length;
      if (!length || gesture.index < length - 1) return false;
    }
    return true;
  }

  function beginProfileReveal(gesture) {
    if (!profileEl || !gesture || !gesture.slide) return false;
    if (profileOpen || profileRevealing || profileClosing) return false;
    var post = postForSlide(gesture.slide);
    if (!post || !post.uid) return false;

    clearProfileHideTimer();
    pauseAllVideos();
    prepareProfile(post);
    profileRevealing = true;
    gesture.profileDrag = true;
    gesture.profileWidth = profileWidth();
    overlay.classList.add('reel-profile-open');
    profileEl.classList.add('reel-profile--visible', 'reel-profile--dragging');
    profileEl.classList.remove('reel-profile--open');
    profileEl.setAttribute('aria-hidden', 'true');
    setInert(profileEl, true);
    setProfileOffset(gesture.profileWidth);
    syncAuthorTabStops();
    return true;
  }

  function updateProfileReveal(gesture, x) {
    if (!profileRevealing || !gesture) return;
    var width = gesture.profileWidth || profileWidth();
    var reveal = Math.max(0, gesture.x - x);
    setProfileOffset(width - reveal);
  }

  function finishProfileReveal(gesture, x) {
    if (!profileRevealing || !gesture) return;
    var width = gesture.profileWidth || profileWidth();
    var reveal = Math.max(0, gesture.x - x);
    var threshold = Math.max(80, width * 0.25);
    if (reveal >= threshold) commitProfileOpen(gesture);
    else cancelProfileReveal();
  }

  function commitProfileOpen(gesture) {
    if (!profileEl || !profileRevealing || profileOpen || profileClosing) return;
    var post = gesture ? postForSlide(gesture.slide) : null;
    if (!post || !post.uid) {
      cancelProfileReveal();
      return;
    }
    if (!profileState || profileState.uid !== post.uid) prepareProfile(post);

    clearProfileHideTimer();
    profileRevealing = false;
    profileOpen = true;
    profileClosing = false;
    if (!profileOpener && activeSlide) {
      profileOpener = activeSlide.querySelector('.reel-author-btn') || null;
    }
    profileEl.classList.remove('reel-profile--dragging');
    profileEl.classList.add('reel-profile--open');
    profileEl.style.transform = isDesktopLayout() ? '' : 'translateX(0px)';
    profileEl.setAttribute('aria-hidden', 'false');
    setInert(profileEl, false);
    setOverlayProfileLabel(true);
    focusProfileBack();
    setReelBackgroundInert(true);
    if (gesture) gesture.profileDrag = false;
  }

  function cancelProfileReveal() {
    if (!profileRevealing || !profileEl) return;
    profileRevealing = false;
    profileEl.classList.remove('reel-profile--open', 'reel-profile--dragging');
    if (!profileOpen) {
      profileEl.setAttribute('aria-hidden', 'true');
      setInert(profileEl, true);
    }
    if (isDesktopLayout()) {
      profileEl.style.transform = '';
    } else {
      setProfileOffset(profileWidth());
    }
    clearProfileHideTimer();
    scheduleProfileFinish();
  }

  function bindProfileEvents() {
    if (profileEventsBound) return;
    profileEventsBound = true;

    if (profileBackBtn) profileBackBtn.addEventListener('click', closeProfile);

    if (profileEl) {
      profileEl.addEventListener('transitionend', function (event) {
        if (event.target !== profileEl) return;
        if (event.propertyName && event.propertyName !== 'transform') return;
        if (profileClosing || (!profileOpen && !profileRevealing)) finishProfileHide();
      });
    }

    if (overlay) {
      overlay.addEventListener('cancel', function (event) {
        event.preventDefault();
        if (!profileOpen && !profileRevealing && !profileClosing) return;
        if (profileOpen) closeProfile();
        else cancelProfileReveal();
      });
      // 桌面版主页是居中弹层；点击外层遮罩关闭，移动端仍用返回按钮/手势。
      overlay.addEventListener('click', function (event) {
        if (profileEntryUid || !isDesktopLayout() || !profileOpen || profileClosing) return;
        if (event.target === overlay) closeProfile();
      });
    }
  }

  function openReel() {
    if (!overlay) initDOMRefs();
    if (!overlay || isReelOpen()) return;

    // 每次打开都是全新会话：清掉旧 observer/媒体/DOM，并让旧请求失效
    cleanupReel();
    pausePageVideos();
    var activeEl = document.activeElement;
    if (activeEl instanceof HTMLElement && activeEl !== document.body && activeEl !== document.documentElement) {
      reelOpener = activeEl;
    } else if (overlay.hasAttribute('data-reel-auto-open')) {
      reelOpener = document.getElementById('reel-open-btn');
    } else {
      reelOpener = null;
    }

    if (supportsNativeDialog()) {
      overlay.showModal();
    } else {
      overlay.setAttribute('role', 'dialog');
      overlay.setAttribute('aria-modal', 'true');
      overlay.setAttribute('aria-label', overlay.getAttribute('aria-label') || 'Reel 全屏浏览');
      overlay.classList.add('active');
      overlay.setAttribute('open', '');
      reelBodyOverflow = document.body.style.overflow;
      document.body.style.overflow = 'hidden';
      container.focus({ preventScroll: true });
    }

    if (scheduleReelVideoFit) scheduleReelVideoFit();
    if (profileEntryUid) {
      var returnLabel = '返回关注';
      if (profileBackBtn) {
        profileBackBtn.setAttribute('aria-label', returnLabel);
        profileBackBtn.title = returnLabel;
      }
      openProfile({ uid: profileEntryUid });
      return;
    }

    updateMuteBtn();
    if (container) container.scrollTop = 0;
    if (reelStartPost) {
      reelPosts = [reelStartPost];
      renderSlides([reelStartPost]);
      reelStartPost = null;
    }
    loadLocalFeedAvatars();
    loadMore(true);
  }

  // ── 关闭 Reel ─────────────────────────────────────────────────
  function closeReel() {
    if (!isReelOpen()) return;
    if (supportsNativeDialog()) overlay.close();
    else {
      document.body.style.overflow = reelBodyOverflow;
      finishReelClose();
    }
  }

  function finishReelClose() {
    if (routeReturnInProgress) return;
    cleanupReel();
    restoreReelFocus();
    var params = new URLSearchParams(window.location.search);
    var uid = reelUserId();
    if (params.get('view') === 'reel' && uid) {
      routeReturnInProgress = true;
      window.location.replace('/user/' + encodeURIComponent(uid) + '?view=profile');
    } else if (profileEntryUid) {
      routeReturnInProgress = true;
      window.location.replace('/following');
    }
  }

  // 关闭/重开时释放全部资源，并让在途请求老化
  function cleanupReel() {
    reelGeneration++;
    resetProfileImmediate();
    resetReelGesture(false);
    if (reelAbort) {
      try { reelAbort.abort(); } catch (err) {}
      reelAbort = null;
    }
    reelLoading = false;
    reelExhausted = false;
    reelErrored = false;
    reelFeedOffset = 0;
    reelPosts = [];
    localAvatars.clear();
    activeSlide = null;
    clearReelAutoScroll();
    pendingAutoAdvance = null;
    reelScrolling = false;
    if (reelScrollTimer) {
      clearTimeout(reelScrollTimer);
      reelScrollTimer = 0;
    }

    if (reelObserver) {
      reelObserver.disconnect();
      reelObserver = null;
    }
    if (reelFallbackScroll && container) {
      container.removeEventListener('scroll', reelFallbackScroll);
      reelFallbackScroll = null;
    }
    if (reelFallbackRaf) {
      cancelAnimationFrame(reelFallbackRaf);
      reelFallbackRaf = 0;
    }
    if (viewportResizeTimer) { clearTimeout(viewportResizeTimer); viewportResizeTimer = 0; }
    if (viewportResizeRaf) { cancelAnimationFrame(viewportResizeRaf); viewportResizeRaf = 0; }

    if (container) {
      var slides = container.querySelectorAll('.reel-slide');
      for (var i = 0; i < slides.length; i++) releaseSlideMedia(slides[i]);
      if (typeof container.replaceChildren === 'function') {
        container.replaceChildren();
      } else {
        container.textContent = '';
      }
      container.scrollTop = 0;
    }
    statusEl = null;

    if (overlay) { overlay.classList.remove('active'); overlay.removeAttribute('open'); }
    pausedByUser = lastTap = null;
    closeSettings();
  }

  // ── 状态占位（加载 / 空 / 可重试错误） ─────────────────────────
  function removeStatus() {
    if (statusEl && statusEl.parentNode) {
      statusEl.parentNode.removeChild(statusEl);
    }
    statusEl = null;
  }

  function showStatus(message, opts) {
    removeStatus();
    if (!container) return;

    var el = document.createElement('div');
    el.className = 'reel-loading-slide reel-status';

    var text = document.createElement('div');
    text.className = 'reel-status-text';
    text.textContent = message;
    el.appendChild(text);

    if (opts && opts.error) {
      el.classList.add('reel-status-error');
      el.setAttribute('role', 'alert');
    } else {
      el.setAttribute('role', 'status');
    }

    if (opts && opts.retry) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'reel-retry-btn';
      btn.textContent = '重试';
      btn.addEventListener('click', function () { loadMore(true); });
      el.appendChild(btn);
    }

    container.appendChild(el);
    statusEl = el;
  }

  // ── 加载更多（带代际/abort/错误重试/终止判断） ──────────────────
  function loadMore(force) {
    if (reelLoading || reelExhausted) return Promise.resolve();
    if (reelErrored && !force) return Promise.resolve();

    reelErrored = false;
    showStatus('加载中…', null);

    return fetchMore().then(function (result) {
      if (!result || result.stale || result.aborted) return;
      removeStatus();

      if (result.error) {
        reelErrored = true;
        showStatus(
          '加载失败。' + listErrorMessage(result.error),
          { error: true, retry: true }
        );
        return;
      }

      if (result.posts.length) renderSlides(result.posts);
      if (reelPosts.length === 0) {
        showStatus(localFeed ? '本机还没有' + localTitle + '的作品' : '暂无作品', null);
        return;
      }
      updateMediaWindow();
    });
  }

  // ── 从 API 拉取下一批 Reel 数据 ────────────────────────────────
  function fetchMore() {
    if (reelLoading || reelExhausted) {
      return Promise.resolve({ posts: [], stale: true });
    }

    if (localFeed) {
      var batch = localFeed.slice(reelFeedOffset, reelFeedOffset + REEL_LIMIT);
      reelFeedOffset += batch.length;
      reelExhausted = reelFeedOffset >= localFeed.length;
      var uniqueBatch = appendUniquePosts(batch);
      return Promise.resolve({ posts: uniqueBatch });
    }
    var generation = reelGeneration;
    var controller = typeof AbortController === 'function' ? new AbortController() : null;
    reelAbort = controller;
    reelLoading = true;

    var fetchOptions = controller ? { signal: controller.signal } : undefined;
    var feedMode = reelFeedMode();
    var userId = reelUserId();
    var feedUrl;
    if (feedMode === 'timeline') {
      feedUrl = '/api/timeline?offset=' + reelFeedOffset + '&limit=' + REEL_LIMIT;
    } else if (feedMode === 'user' && userId) {
      feedUrl = '/api/users/' + encodeURIComponent(userId) + '?offset=' + reelFeedOffset + '&limit=' + REEL_LIMIT;
    } else {
      feedUrl = '/api/random?limit=' + REEL_LIMIT;
    }
    return fetchJSON(feedUrl, fetchOptions)
      .then(function (data) {
        if (generation !== reelGeneration) {
          return { posts: [], stale: true };
        }
        var posts = (data && Array.isArray(data.posts)) ? data.posts : [];
        if (feedMode === 'user') {
          posts.forEach(function (post) {
            post.uid = post.uid || userId;
            post.nickname = post.nickname || data.nickname;
          });
          if (reelFeedOffset === 0 && reelPosts.length) {
            syncReelAvatars(new Map([[userId, data && data.profile && data.profile.avatar_url]]));
          }
        }
        var total = (data && typeof data.total === 'number') ? data.total : null;
        var hasMore = data && data.has_more;
        var uniquePosts = appendUniquePosts(posts);

        if (feedMode === 'timeline' || feedMode === 'user') {
          reelFeedOffset += posts.length;
          if (!posts.length || posts.length < REEL_LIMIT || hasMore === false) {
            reelExhausted = true;
          }
        } else if (posts.length < REEL_LIMIT ||
            (total !== null && total <= REEL_LIMIT)) {
          // 随机流：短批、空批或总量已不超过单批上限时不再请求
          reelExhausted = true;
        }
        return { posts: uniquePosts };
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') {
          return { posts: [], aborted: true };
        }
        if (generation !== reelGeneration) {
          return { posts: [], stale: true };
        }
        console.error('[reel] fetch error:', err);
        return { posts: [], error: err };
      })
      .finally(function () {
        if (generation === reelGeneration) {
          reelLoading = false;
          if (reelAbort === controller) reelAbort = null;
        }
      });
  }

  // ── 渲染一批 slide 并追加到容器 ──────────────────────────────
  function renderSlides(posts) {
    ensureObserver();
    var frag = document.createDocumentFragment();
    posts.forEach(function (post) {
      var slide = buildSlide(post);
      frag.appendChild(slide);
      if (reelObserver) reelObserver.observe(slide);
    });
    container.appendChild(frag);
    updateMuteBtn();
    if (autoAdvanceEnabled && pendingAutoAdvance && pendingAutoAdvance === activeSlide) {
      var pending = pendingAutoAdvance;
      pendingAutoAdvance = null;
      advanceToNextSlide(pending);
    }
    if (profileOpen || profileRevealing || profileClosing) setReelPlaybackTabStops(true);
    syncAuthorTabStops();
    trimSlides();
    scheduleFallbackActive();
  }

  // 显式 DOM 上限：移除离当前 slide 较远（靠前）的 slide
  function stabilizeViewportAfterResize() {
    if (!container || !isReelOpen()) return;
    if (viewportResizeRaf) cancelAnimationFrame(viewportResizeRaf);
    viewportResizeRaf = requestAnimationFrame(function () {
      viewportResizeRaf = 0;
      // The automatic transition already owns the scroll position. A mobile
      // toolbar resize must not realign it to the outgoing active slide.
      if (!isReelOpen() || reelScrolling) return;
      if (activeSlide && !reelSlideIsAligned(activeSlide)) container.scrollTop = activeSlide.offsetTop;
      scheduleFallbackActive();
    });
  }

  // Size only the painted video to the room above the tab. Keep the full
  // video and slide layout boxes used by Huawei Browser and scroll snap.
  function bindReelVideoFit() {
    var tab = overlay && overlay.querySelector('.reel-tab-bar');
    if (!container || !tab) return;
    var frame = 0;
    var previousScale;
    function measure() {
      frame = 0;
      if (!isReelOpen()) return;
      var reel = container.getBoundingClientRect();
      var nav = tab.getBoundingClientRect();
      if (!reel.height || !nav.height) return;
      // Allow one CSS pixel for fractional snap/viewport coordinates.
      var scale = Math.min(1, (nav.top - reel.top - 1) / reel.height);
      if (scale <= 0 || scale === previousScale) return;
      previousScale = scale;
      overlay.style.setProperty('--reel-safe-video-scale', String(scale));
    }
    function schedule() {
      if (!frame) frame = requestAnimationFrame(measure);
    }
    if (typeof ResizeObserver === 'function') {
      var observer = new ResizeObserver(schedule);
      observer.observe(container);
      observer.observe(tab);
    }
    window.addEventListener('resize', schedule, { passive: true });
    if (window.visualViewport) window.visualViewport.addEventListener('resize', schedule, { passive: true });
    window.addEventListener('pageshow', schedule);
    scheduleReelVideoFit = schedule;
  }

  function handleViewportResize() {
    if (!isReelOpen()) return;
    if (viewportResizeTimer) clearTimeout(viewportResizeTimer);
    viewportResizeTimer = setTimeout(function () {
      viewportResizeTimer = 0;
      stabilizeViewportAfterResize();
    }, 120);
  }

  function handleReelKeydown(e) {
    if (!isReelOpen() || settingsAreOpen() || overlay.querySelector('.lightbox[open], .lightbox.active')) return;
    if (!profileOpen && !profileRevealing && !profileClosing && activeSlide && !e.target.closest('input, textarea, select') && !e.metaKey && !e.altKey && !e.ctrlKey) {
      if (e.key === ' ' && !e.target.closest('button, a')) {
        e.preventDefault();
        if (!e.repeat) togglePlayback(activeSlide);
      } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        var current = reelAutoScroll ? fallbackVisibleSlide() : activeSlide;
        interruptReelAutoScroll();
        var target = current && (e.key === 'ArrowDown' ? current.nextElementSibling : current.previousElementSibling);
        if (target && !reelScrolling) scrollReelAxis(container, 'top', target.offsetTop);
      } else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
        var track = activeSlide.querySelector('.reel-img-track');
        if (track) {
          e.preventDefault();
          finishGalleryGesture({ track: track, index: galleryIndex(track) }, e.key === 'ArrowLeft' ? -1 : 1);
        }
      }
    }
    if (supportsNativeDialog()) return;
    var profileEngaged = profileOpen || profileRevealing || profileClosing;
    if (e.key === 'Escape') {
      e.preventDefault();
      if (profileEngaged) {
        if (profileOpen) closeProfile();
        else cancelProfileReveal();
      } else if (new URLSearchParams(location.search).get('view') === 'reel' && reelUserId()) {
        closeReel();
      }
      return;
    }
    if (e.key !== 'Tab') return;
    var scope = profileEngaged && profileEl ? profileEl : overlay;
    if (!scope) return;
    var focusables = Array.prototype.slice.call(scope.querySelectorAll('button, input, [href], [tabindex]'))
      .filter(function (el) {
        if (!profileEngaged && el.closest && el.closest('.reel-profile')) return false;
        return el.tabIndex >= 0 && el.getClientRects().length && !el.disabled && !el.closest('[inert]');
      });
    if (!focusables.length) return;
    var first = focusables[0], last = focusables[focusables.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  }

  function trimSlides() {
    if (!container) return;
    var slides = container.querySelectorAll('.reel-slide');
    if (slides.length <= MAX_SLIDES) return;

    var slideHeight = container.clientHeight || window.innerHeight || 1;
    var activeIdx = activeSlide
      ? Array.prototype.indexOf.call(slides, activeSlide)
      : Math.round(container.scrollTop / slideHeight);
    if (activeIdx < 0) activeIdx = 0;

    var fromStart = Math.min(slides.length - MAX_SLIDES, activeIdx);
    for (var i = 0; i < fromStart; i++) removeSlide(slides[i]);

    slides = container.querySelectorAll('.reel-slide');
    var excess = slides.length - MAX_SLIDES;
    for (var j = slides.length - 1; j >= 0 && excess > 0; j--) {
      if (slides[j] === activeSlide) continue;
      removeSlide(slides[j]);
      excess--;
    }

    if (fromStart > 0) {
      container.scrollTop = Math.max(0, container.scrollTop - fromStart * slideHeight);
    }
  }

  function removeSlide(slide) {
    releaseSlideMedia(slide);
    if (reelObserver) reelObserver.unobserve(slide);
    if (slide.parentNode) slide.parentNode.removeChild(slide);
    if (activeSlide === slide) activeSlide = null;
  }

  // ── 构建单个 slide ────────────────────────────────────────────
  function buildSlide(post) {
    var slide = document.createElement('div');
    slide.className = 'reel-slide';
    slide.dataset.idx = reelPosts.indexOf(post);
    slide.setAttribute('aria-hidden', 'true');

    var media = post.media || [];
    var hasVideo = media.some(function (m) { return m.type === 'video'; });

    if (hasVideo) {
      buildVideoSlide(slide, post);
    } else {
      buildImageSlide(slide, post);
    }

    // 底部信息叠加层
    var info = document.createElement('div');
    info.className = 'reel-info';

    var name = authorName(post);
    var nick = document.createElement('button');
    nick.type = 'button';
    nick.className = 'reel-nickname reel-author-btn';
    nick.tabIndex = -1;
    nick.setAttribute('aria-label', '查看 @' + name + ' 的主页');

    nick.textContent = '@' + name;
    var avatar = document.createElement('button');
    avatar.type = 'button';
    avatar.className = 'reel-avatar';
    avatar.tabIndex = -1;
    avatar.setAttribute('aria-label', nick.getAttribute('aria-label'));
    avatar.dataset.avatarUid = post.uid || '';
    var avatarURL = localFeed ? localAvatars.get(post.uid) : post.avatar_url;
    renderUserAvatar(avatar, name, post.uid, avatarURL, { lazy: true, lowPriority: true });
    [avatar, nick].forEach(function (button) {
      button.addEventListener('click', function () { openProfile(post, button); });
    });
    if (media.length) ReelControls.buildActions(slide, post, avatar, toggleMute);

    var meta = document.createElement('div');
    meta.className = 'reel-desktop-meta';
    var metaLabel = post.media_type_cn || (hasVideo ? '视频' : '图集');
    meta.textContent = metaLabel + (post.create_time_display ? ' · ' + post.create_time_display : '');

    var desc = document.createElement('div');
    desc.className = 'reel-desc';
    if (post.desc) desc.innerHTML = highlightHashtags(post.desc);

    var desktopHint = document.createElement('div');
    desktopHint.className = 'reel-desktop-hint';
    desktopHint.textContent = '↑ ↓ 切换作品  ·  ' + (hasVideo ? '空格 播放 / 暂停' : '← → 切换图片');

    info.appendChild(meta);
    info.appendChild(nick);
    if (post.desc) info.appendChild(desc);
    info.appendChild(desktopHint);
    slide.appendChild(info);

    return slide;
  }

  // 视频 slide 使用普通 DOM video；视频由浏览器直接合成，Reel 只管理生命周期和自定义操作栏。
  function buildVideoSlide(slide, post) {
    var media = post.media || [];
    var videoMedia = null;
    for (var i = 0; i < media.length; i++) {
      if (media[i].type === 'video') { videoMedia = media[i]; break; }
    }
    if (!videoMedia) return;

    var video = document.createElement('video');
    video.className = 'reel-video';
    slide._reelVideo = video;
    video.dataset.reelSrc = videoMedia.url || '';
    video.muted = reelMuted;
    video.playsInline = true;
    video.setAttribute('playsinline', '');
    video.setAttribute('webkit-playsinline', '');
    video.loop = !autoAdvanceEnabled;
    video.preload = 'metadata';
    var poster = videoMedia.poster || videoMedia.poster_url || videoMedia.thumbnail || '';
    if (poster) {
      video.dataset.reelPoster = poster;
      video.setAttribute('poster', poster);
    }

    var status = document.createElement('div');
    status.className = 'reel-media-status';
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.textContent = '正在加载视频…';

    var playback = document.createElement('button');
    playback.type = 'button';
    playback.className = 'reel-playback-btn';
    playback.classList.add('is-play');
    playback.innerHTML = '<svg aria-hidden="true" viewBox="0 0 48 52"><path d="M5 6Q5 0 11 3L44 22Q51 26 44 30L11 49Q5 52 5 46Z"/></svg><span>重试播放</span>';
    playback.setAttribute('aria-label', '播放视频');
    playback.hidden = true;
    playback.addEventListener('click', function () { togglePlayback(slide); });
    if (window.MediaRuntime) {
      MediaRuntime.bindStatus(video, status, function () { showPlaybackFallback(slide, true); }, { waitForFrame: true });
    }
    video.addEventListener('ended', function () {
      if (slide !== activeSlide || !isReelOpen() || document.hidden || !autoAdvanceEnabled) return;
      if (reelScrolling || reelGesture || !slide.nextElementSibling && reelExhausted) { showPlaybackFallback(slide, false); return; }
      advanceToNextSlide(slide);
    });
    video.addEventListener('playing', function () {
      if (!window.MediaRuntime) setVideoStatus(slide, '', false);
      var btn = slide.querySelector('.reel-playback-btn');
      if (btn && slide === activeSlide) btn.hidden = true;
    });
    video.addEventListener('pause', function () {
      var btn = slide.querySelector('.reel-playback-btn');
      if (btn && slide === activeSlide && video.paused && !video.ended && !video.error && !document.hidden && !profileOpen && !profileRevealing) {
        showPlaybackFallback(slide, false);
      }
    });
    slide.appendChild(video);
    slide.appendChild(status);
    slide.appendChild(playback);
    ReelControls.bindProgress(slide, video);
    slide.dataset.type = 'video';
  }

  // 图集 slide（src 延迟到邻近时才分配）
  function buildImageSlide(slide, post) {
    var media = post.media || [];
    var imgMedia = media.filter(function (m) { return m.type === 'image'; });
    if (imgMedia.length === 0) return;

    var track = document.createElement('div');
    track.className = 'reel-img-track';

    imgMedia.forEach(function (m) {
      var item = document.createElement('div');
      item.className = 'reel-img-item';

      var img = document.createElement('img');
      img.dataset.reelSrc = m.url || '';
      img.decoding = 'async';
      img.draggable = false;
      img.alt = '作品图片';

      item.appendChild(img);
      track.appendChild(item);
    });

    slide.appendChild(track);
    slide.dataset.type = 'image';

    // 多张图时渲染点指示器
    if (imgMedia.length > 1) {
      var dots = buildDots(imgMedia.length);
      slide.appendChild(dots);
      bindDotSync(track, dots);
    }
  }

  // 点指示器
  function buildDots(count) {
    var wrap = document.createElement('div');
    wrap.className = 'reel-dots';
    wrap.setAttribute('role', 'group');
    wrap.setAttribute('aria-label', '第 1 张，共 ' + count + ' 张');
    wrap.dataset.page = '1 / ' + count;
    if (count > 12) return wrap;
    for (var i = 0; i < count; i++) {
      var dot = document.createElement('div');
      dot.className = 'reel-dot' + (i === 0 ? ' active' : '');
      dot.setAttribute('aria-hidden', 'true');
      wrap.appendChild(dot);
    }
    return wrap;
  }

  // 滚动期间只同步指示点，停稳后再更新媒体窗口。
  function bindDotSync(track, dots) {
    var settleTimer = 0;
    var allDots = dots.querySelectorAll('.reel-dot');
    var lastIndex = 0;
    var rafId = 0;
    var slide = track.parentElement;

    function syncDotsNow() {
      rafId = 0;
      var idx = galleryIndex(track);
      if (idx === lastIndex) return;
      if (allDots.length) {
        allDots[lastIndex].classList.remove('active');
        allDots[idx].classList.add('active');
      }
      dots.dataset.page = (idx + 1) + ' / ' + track.children.length;
      lastIndex = idx;
    }

    function settleGallery(force) {
      if (reelGesture && reelGesture.track === track) return;
      if (!slide.isConnected || !isReelOpen()) return;
      var target = galleryTargets.get(track);
      if (target !== undefined) {
        var left = target * track.clientWidth;
        if (Math.abs(track.scrollLeft - left) >= 1) {
          if (!force) return;
          track.scrollLeft = left;
        }
        galleryTargets.delete(track);
        track.classList.remove('reel-img-track--dragging');
      }
      clearTimeout(settleTimer);
      var current = galleryIndex(track);
      dots.setAttribute('aria-label', '第 ' + (current + 1) + ' 张，共 ' + track.children.length + ' 张');
      if (slide === activeSlide) syncGalleryMedia(track, current, 1);
    }

    function scheduleSettle() {
      clearTimeout(settleTimer);
      settleTimer = setTimeout(function () { settleGallery(true); }, 140);
    }

    track.addEventListener('scroll', function () {
      if (!rafId) rafId = requestAnimationFrame(syncDotsNow);
      if (!reelGesture || reelGesture.track !== track) scheduleSettle();
    }, { passive: true });
    if ('onscrollsnapchange' in track) track.addEventListener('scrollsnapchange', function () { settleGallery(false); });
    track.addEventListener('scrollend', function () { settleGallery(false); }, { passive: true });
    track.addEventListener('reelgallerysettle', function () {
      scheduleSettle();
      settleGallery(false);
    });
  }

  function galleryIndex(track) {
    return Math.max(0, Math.min(track.children.length - 1,
      Math.round(track.scrollLeft / Math.max(track.clientWidth, 1))));
  }

  function syncGalleryMedia(track, current, radius) {
    var imgs = track.querySelectorAll('img[data-reel-src]');
    for (var i = 0; i < imgs.length; i++) {
      if (Math.abs(i - current) <= radius) {
        var src = imgs[i].getAttribute('data-reel-src');
        if (src && imgs[i].getAttribute('src') !== src) imgs[i].setAttribute('src', src);
      } else if (imgs[i].hasAttribute('src')) {
        imgs[i].removeAttribute('src');
      }
    }
  }

  // ── 媒体按邻近窗口分配/释放 src ────────────────────────────────
  function assignSlideMedia(slide, distance) {
    if (!slide) return;
    var priority = distance === 0 ? 'auto' : distance === 1 ? 'auto' : 'metadata';

    var video = slide._reelVideo;
    if (video) {
      var videoSrc = video.getAttribute('data-reel-src');
      var poster = video.dataset.reelPoster;
      if (poster && video.getAttribute('poster') !== poster) video.setAttribute('poster', poster);
      video.preload = priority;
      if (videoSrc && video.getAttribute('src') !== videoSrc) {
        video.muted = reelMuted;
        video.setAttribute('src', videoSrc);
        if (priority === 'auto') video.load();
      }
      return;
    }

    var track = slide.querySelector('.reel-img-track');
    if (track) syncGalleryMedia(track, galleryIndex(track), distance === 0 ? 1 : 0);
  }

  function releaseSlideMedia(slide) {
    if (!slide) return;
    var playback = slide.querySelector('.reel-playback-btn');
    if (playback) playback.hidden = true;
    var video = slide._reelVideo;
    if (video) {
      if (!video.paused) video.pause();
      if (video.hasAttribute('src')) {
        video.removeAttribute('src');
        video.removeAttribute('poster');
        video.load();
      }
    }

    var imgs = slide.querySelectorAll('img[data-reel-src]');
    for (var j = 0; j < imgs.length; j++) {
      if (imgs[j].hasAttribute('src')) imgs[j].removeAttribute('src');
    }
  }

  function updateMediaWindow() {
    if (!container || !activeSlide) return;
    var slides = container.querySelectorAll('.reel-slide');
    var activeIdx = Array.prototype.indexOf.call(slides, activeSlide);
    if (activeIdx < 0) return;

    for (var i = 0; i < slides.length; i++) {
      var distance = i - activeIdx;
      if (Math.abs(distance) <= 1) assignSlideMedia(slides[i], distance);
      else releaseSlideMedia(slides[i]);
    }
  }

  function reelSlideIsAligned(slide) {
    return !!slide && slide.parentElement === container && Math.abs(container.scrollTop - slide.offsetTop) <= 2;
  }

  function clearReelAutoScroll() {
    if (!reelAutoScroll) return;
    clearTimeout(reelAutoScroll.timer);
    container.style.scrollSnapType = reelAutoScroll.snapType;
    reelAutoScroll = null;
  }

  function interruptReelAutoScroll() {
    if (!reelAutoScroll) return;
    // Cancel the running smooth scroll before handing the scroller back to input.
    container.scrollTop = container.scrollTop;
    clearReelAutoScroll();
    settleReelSlide();
  }

  function finishReelAutoScroll(force) {
    var target = reelAutoScroll.target;
    if (target.parentElement === container && !reelSlideIsAligned(target)) {
      if (!force) return;
      // One bounded correction if smooth scrolling was interrupted or its
      // pixel destination changed when the mobile viewport resized.
      container.scrollTop = target.offsetTop;
    }
    clearReelAutoScroll();
    settleReelSlide(target);
    if (activeSlide !== target && activeSlide && activeSlide._reelVideo && activeSlide._reelVideo.ended) {
      showPlaybackFallback(activeSlide, false);
    }
  }

  function settleReelSlide(snapped) {
    if (!container || !isReelOpen()) return;
    if (reelAutoScroll) {
      finishReelAutoScroll(false);
      return;
    }
    if (reelScrollTimer) { clearTimeout(reelScrollTimer); reelScrollTimer = 0; }
    reelScrolling = false;
    var slide = reelSlideIsAligned(snapped) ? snapped : fallbackVisibleSlide();
    if (slide) activateSlide(slide);
  }

  function markReelScrolling() {
    if (!container || !isReelOpen()) return;
    reelScrolling = true;
    if (reelScrollTimer) clearTimeout(reelScrollTimer);
    var generation = reelGeneration;
    reelScrollTimer = setTimeout(function () {
      reelScrollTimer = 0;
      if (generation !== reelGeneration || !isReelOpen()) return;
      settleReelSlide();
    }, 140);
  }

  function prewarmSlide(slide) {
    if (!slide || !container) return;
    var slides = container.querySelectorAll('.reel-slide');
    var index = Array.prototype.indexOf.call(slides, slide);
    var activeIndex = activeSlide ? Array.prototype.indexOf.call(slides, activeSlide) : index;
    if (index < 0 || activeIndex < 0 || Math.abs(index - activeIndex) > 1) return;
    assignSlideMedia(slide, index - activeIndex);
  }

  function bindReelSettleEvents() {
    if (reelSettleBound || !container) return;
    reelSettleBound = true;
    container.addEventListener('scroll', markReelScrolling, { passive: true });
    container.addEventListener('wheel', interruptReelAutoScroll, { passive: true });
    if ('onscrollend' in container) container.addEventListener('scrollend', function (event) {
      if (event.target === container) settleReelSlide();
    }, { passive: true });
    if ('onscrollsnapchanging' in container) {
      container.addEventListener('scrollsnapchanging', function (event) {
        if (event.target === container) prewarmSlide(event.snapTargetBlock);
      }, { passive: true });
    }
    if ('onscrollsnapchange' in container) {
      container.addEventListener('scrollsnapchange', function (event) {
        if (event.target === container) settleReelSlide(event.snapTargetBlock);
      }, { passive: true });
    }
  }

  function resumeActiveSlide() {
    if (!isReelOpen() || profileOpen || profileRevealing) return;
    if (!activeSlide || !activeSlide.isConnected || !container || !container.contains(activeSlide)) return;
    if (reelScrolling) return;
    updateMediaWindow();
    if (pausedByUser === activeSlide || prefersReducedMotion()) showPlaybackFallback(activeSlide, false);
    else playSlideVideo(activeSlide);
  }

  function bindVisibilityLifecycle() {
    document.addEventListener('visibilitychange', function () {
      if (document.hidden) {
        wasHidden = true;
        pauseAllVideos();
        return;
      }
      if (wasHidden) {
        wasHidden = false;
        resumeActiveSlide();
      }
    });
  }

  function finishGalleryGesture(gesture, direction) {
    var track = gesture.track;
    var index = Math.max(0, Math.min(track.children.length - 1, gesture.index + direction));
    var left = index * track.clientWidth;
    // A second swipe can start before the previous animation has settled.
    var image = track.children[index].querySelector('img[data-reel-src]');
    if (image && !image.hasAttribute('src') && image.dataset.reelSrc) image.src = image.dataset.reelSrc;
    // Do not re-enable snap mid-animation: it can pull the track to another page.
    galleryTargets.set(track, index);
    track.classList.add('reel-img-track--dragging');
    if (Math.abs(track.scrollLeft - left) >= 1) scrollReelAxis(track, 'left', left);
    track.dispatchEvent(new Event('reelgallerysettle'));
  }

  function cancelGalleryGesture(gesture) {
    if (!gesture || !gesture.track) return;
    if (gesture.frame) cancelAnimationFrame(gesture.frame);
    gesture.frame = 0;
    gesture.track.classList.remove('reel-img-track--dragging');
    galleryTargets.delete(gesture.track);
    gesture.track.scrollLeft = gesture.left;
    gesture.track.dispatchEvent(new Event('reelgallerysettle'));
  }

  function resetReelGesture(restore) {
    var gesture = reelGesture;
    reelGesture = null;
    if (!gesture) return;
    if (gesture.frame) cancelAnimationFrame(gesture.frame);
    if (gesture.profileDrag) {
      if (restore) cancelProfileReveal();
      return;
    }
    if (!gesture.track) return;
    if (restore) cancelGalleryGesture(gesture);
  }

  function scrollReelAxis(scroller, axis, offset) {
    var options = { behavior: prefersReducedMotion() ? 'auto' : 'smooth' };
    options[axis] = offset;
    try { scroller.scrollTo(options); }
    catch (err) { scroller[axis === 'left' ? 'scrollLeft' : 'scrollTop'] = offset; }
  }

  function bindReelGesture() {
    if (reelGestureBound || !container) return;
    reelGestureBound = true;

    // Wait only for a possible second tap, never pause underneath a heart animation.
    function tap(slide, x, y) {
      if (slide !== activeSlide || !slide.dataset.type || reelScrolling || profileOpen || settingsAreOpen()) return;
      if (lastTap && lastTap.slide === slide && Math.hypot(x - lastTap.x, y - lastTap.y) < 48) {
        lastTap = null;
        ReelControls.doubleTap(slide, postForSlide(slide), x, y);
        return;
      }
      var pending = lastTap = { slide: slide, x: x, y: y };
      setTimeout(function () {
        if (lastTap !== pending) return;
        lastTap = null;
        if (!settingsAreOpen() && !profileRevealing && !reelGesture) togglePlayback(slide);
      }, 230);
    }

    function begin(target, x, y, id, captureTarget) {
      resetReelGesture(true);
      if (!target || !isReelOpen()) return null;
      interruptReelAutoScroll();
      var track = target.querySelector('.reel-img-track');
      if (track && track.children.length < 2) track = null;
      var gesture = {
        id: id, x: x, y: y, start: performance.now(), slide: target, track: track, axis: null, frame: 0,
        left: track ? track.scrollLeft : 0,
        width: track ? Math.max(1, track.clientWidth) : 1,
        index: track ? galleryIndex(track) : 0
      };
      reelGesture = gesture;
      if (captureTarget && captureTarget.setPointerCapture && id != null) {
        try { captureTarget.setPointerCapture(id); } catch (err) {}
      }
      return gesture;
    }

    function move(gesture, x, y) {
      if (!gesture || reelGesture !== gesture) return;
      if (Math.hypot(x - gesture.x, y - gesture.y) > 10) gesture.moved = true;
      gesture.axis = gesture.axis || classifySwipe(gesture, { x: x, y: y });
      if (gesture.profileDrag) {
        updateProfileReveal(gesture, x);
        return;
      }
      if (gesture.axis === 'horizontal' && x < gesture.x && gesture.dragLeft === undefined &&
          canStartProfileReveal(gesture) && beginProfileReveal(gesture)) {
        updateProfileReveal(gesture, x);
        return;
      }
      if (gesture.axis !== 'horizontal' || !gesture.track) return;
      if (!gesture.track.classList.contains('reel-img-track--dragging')) {
        gesture.track.classList.add('reel-img-track--dragging');
      }
      var min = Math.max(0, gesture.index - 1) * gesture.width;
      var max = Math.min(gesture.track.children.length - 1, gesture.index + 1) * gesture.width;
      gesture.dragLeft = Math.max(min, Math.min(max, gesture.left + gesture.x - x));
      if (!gesture.frame) gesture.frame = requestAnimationFrame(function () {
        gesture.frame = 0;
        if (reelGesture === gesture && gesture.track.isConnected) gesture.track.scrollLeft = gesture.dragLeft;
      });
    }

    function end(gesture, x, y, cancelled) {
      if (!gesture || reelGesture !== gesture) return;
      var axis = gesture.axis || classifySwipe(gesture, { x: x, y: y });
      var dx = x - gesture.x;
      var dy = y - gesture.y;
      if (cancelled) {
        if (gesture.profileDrag) { resetReelGesture(true); return; }
        reelGesture = null;
        if (gesture.axis === 'horizontal' && gesture.track) finishGalleryGesture(gesture, 0);
        else if (gesture.track) gesture.track.dispatchEvent(new Event('reelgallerysettle'));
        return;
      }
      if (gesture.profileDrag) {
        resetReelGesture(false);
        finishProfileReveal(gesture, x);
        return;
      }
      resetReelGesture(false);
      if (!axis && !gesture.moved && Math.hypot(dx, dy) < 10 && performance.now() - gesture.start < 450) {
        tap(gesture.slide, x, y);
      }
      if (axis === 'horizontal' && gesture.track) {
        finishGalleryGesture(gesture, Math.abs(dx) > 30 ? (dx < 0 ? 1 : -1) : 0);
        return;
      }
      if (gesture.track) gesture.track.dispatchEvent(new Event('reelgallerysettle'));
      if (axis !== 'vertical' || Math.abs(dy) <= 30) return;
      var slides = container.querySelectorAll('.reel-slide');
      var current = Array.prototype.indexOf.call(slides, gesture.slide);
      var next = Math.max(0, Math.min(slides.length - 1, current + (dy < 0 ? 1 : -1)));
      if (current >= 0 && next !== current) scrollReelAxis(container, 'top', slides[next].offsetTop);
    }

    if (typeof PointerEvent === 'function') {
      container.addEventListener('pointerdown', function (e) {
        if (!e.isPrimary) { resetReelGesture(true); return; }
        if (e.button !== 0) return;
        var target = e.target.closest('.reel-slide');
        if (!target || e.target.closest('button, a, input, select, textarea')) return;
        begin(target, e.clientX, e.clientY, e.pointerId, container);
      }, { passive: true });
      container.addEventListener('pointermove', function (e) {
        if (!reelGesture || e.pointerId !== reelGesture.id) return;
        move(reelGesture, e.clientX, e.clientY);
      }, { passive: true });
      container.addEventListener('pointerup', function (e) {
        if (!reelGesture || e.pointerId !== reelGesture.id) return;
        end(reelGesture, e.clientX, e.clientY, false);
      }, { passive: true });
      container.addEventListener('pointercancel', function (e) {
        if (!reelGesture || e.pointerId !== reelGesture.id) return;
        end(reelGesture, e.clientX, e.clientY, true);
      }, { passive: true });
      container.addEventListener('lostpointercapture', function () {
        if (reelGesture) resetReelGesture(true);
      }, { passive: true });
      return;
    }

    container.addEventListener('touchstart', function (e) {
      if (e.touches.length !== 1) { resetReelGesture(true); return; }
      var touch = e.touches[0];
      var target = e.target.closest('.reel-slide');
      if (!target || e.target.closest('button, a, input, select, textarea')) return;
      begin(target, touch.clientX, touch.clientY, touch.identifier, null);
    }, { passive: true });
    container.addEventListener('touchmove', function (e) {
      if (!reelGesture || e.touches.length !== 1) return;
      var touch = e.touches[0];
      if (touch.identifier !== reelGesture.id) return;
      move(reelGesture, touch.clientX, touch.clientY);
    }, { passive: true });
    container.addEventListener('touchend', function (e) {
      if (!reelGesture || !e.changedTouches.length) return;
      var touch = e.changedTouches[0];
      if (touch.identifier !== reelGesture.id) return;
      end(reelGesture, touch.clientX, touch.clientY, false);
    }, { passive: true });
    container.addEventListener('touchcancel', function () { resetReelGesture(true); }, { passive: true });
  }

  // ── IntersectionObserver：进入/离开视口时控制视频 ──────────────
  function prefersReducedMotion() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }

  function activateSlide(slide) {
    if (!slide || !slide.isConnected || !container || !container.contains(slide)) return;
    if (profileOpen || profileRevealing) return;
    if (slide === activeSlide) return;
    if (activeSlide) {
      var playback = activeSlide.querySelector('.reel-playback-btn');
      if (playback) playback.hidden = true;
      if (activeSlide.contains(document.activeElement)) container.focus({ preventScroll: true });
      activeSlide.setAttribute('aria-hidden', 'true');
    }
    activeSlide = slide;
    pausedByUser = lastTap = null;
    slide.removeAttribute('aria-hidden');
    syncAuthorTabStops();
    pauseAllVideos();
    updateMediaWindow();
    if (window.ReelControls && ReelControls.resetProgress) ReelControls.resetProgress(activeSlide);
    if (prefersReducedMotion()) showPlaybackFallback(activeSlide, false);
    else playSlideVideo(activeSlide);
    maybeLoadMore();
  }

  function fallbackVisibleSlide() {
    if (!container) return null;
    var slides = container.querySelectorAll('.reel-slide');
    if (!slides.length) return null;
    var center = container.scrollTop + container.clientHeight / 2;
    var nearest = slides[0];
    var distance = Infinity;
    for (var i = 0; i < slides.length; i++) {
      var slideCenter = slides[i].offsetTop + slides[i].offsetHeight / 2;
      var nextDistance = Math.abs(slideCenter - center);
      if (nextDistance < distance) { distance = nextDistance; nearest = slides[i]; }
    }
    return nearest;
  }

  function scheduleFallbackActive() {
    if (reelObserver || !container || reelFallbackRaf) return;
    reelFallbackRaf = requestAnimationFrame(function () {
      reelFallbackRaf = 0;
      var slide = fallbackVisibleSlide();
      if (!activeSlide && !reelScrolling) activateSlide(slide);
      else prewarmSlide(slide);
    });
  }

  function ensureFallbackObserver() {
    if (reelFallbackScroll || !container) return;
    reelFallbackScroll = function () { scheduleFallbackActive(); };
    container.addEventListener('scroll', reelFallbackScroll, { passive: true });
  }

  function ensureObserver() {
    if (reelObserver || !container) return;
    if (typeof IntersectionObserver !== 'function') {
      ensureFallbackObserver();
      return;
    }
    reelObserver = new IntersectionObserver(function (entries) {
      var entering = null;
      entries.forEach(function (entry) {
        if (entry.isIntersecting && entry.intersectionRatio >= 0.6 && (!entering || entry.intersectionRatio >= entering.intersectionRatio)) entering = entry;
        else if (!entry.isIntersecting) {
          var leavingVideo = entry.target._reelVideo;
          if (leavingVideo) leavingVideo.pause();
        }
      });
      if (!entering) return;
      if (!activeSlide && !reelScrolling) activateSlide(fallbackVisibleSlide());
      else prewarmSlide(entering.target);
    }, { threshold: 0.6, root: container });
  }

  function advanceToNextSlide(slide) {
    if (!slide || slide !== activeSlide || !container || !isReelOpen() || profileOpen || profileRevealing || profileClosing) return;
    var slides = container.querySelectorAll('.reel-slide');
    var idx = Array.prototype.indexOf.call(slides, slide);
    if (idx < 0) return;
    var next = slides[idx + 1];
    if (!next) {
      if (!reelExhausted) {
        pendingAutoAdvance = slide;
        loadMore(false);
      }
      return;
    }
    if (reelAutoScroll || reelGesture) return;
    // During programmatic motion only one mechanism may choose the destination.
    // Restore native snapping as soon as the target is reached, or input takes over.
    reelAutoScroll = { target: next, snapType: container.style.scrollSnapType };
    reelScrolling = true;
    container.style.scrollSnapType = 'none';
    prewarmSlide(next);
    reelAutoScroll.timer = setTimeout(function () { finishReelAutoScroll(true); }, 900);
    scrollReelAxis(container, 'top', next.offsetTop);
  }

  function maybeLoadMore() {
    if (!activeSlide || reelErrored) return;
    var slides = container.querySelectorAll('.reel-slide');
    var idx = Array.prototype.indexOf.call(slides, activeSlide);
    if (idx >= slides.length - 3) loadMore(false);
  }

  // ── 静音切换 ──────────────────────────────────────────────────
  function toggleMute() {
    reelMuted = !reelMuted;
    forEachReelVideo(function (video) { video.muted = reelMuted; });
    syncSettingsUI();
    saveReelSettings();
    updateMuteBtn();
  }

  function updateMuteBtn() {
    if (!container) return;
    container.classList.toggle('is-muted', reelMuted);
    container.querySelectorAll('.action-sound').forEach(function (button) {
      button.title = reelMuted ? '取消静音' : '静音';
      button.setAttribute('aria-label', button.title);
    });
  }

  function togglePlayback(slide) {
    if (!slide || slide !== activeSlide || reelScrolling || profileOpen || document.hidden) return;
    lastTap = null;
    var video = slide._reelVideo;
    if (!video) return;
    if (video.paused) {
      pausedByUser = null;
      playSlideVideo(slide);
    } else {
      pausedByUser = slide;
      video.pause();
      showPlaybackFallback(slide, false);
    }
  }

  // ── 工具 ──────────────────────────────────────────────────────
  function forEachReelVideo(fn) {
    if (!container) return;
    Array.prototype.forEach.call(container.children, function (slide) {
      if (slide._reelVideo) fn(slide._reelVideo);
    });
  }

  function pauseAllVideos() {
    forEachReelVideo(function (video) { if (!video.paused) video.pause(); });
  }

  function pausePageVideos() {
    var videos = document.querySelectorAll('video');
    for (var i = 0; i < videos.length; i++) {
      if (container && container.contains(videos[i])) continue;
      if (!videos[i].paused) videos[i].pause();
    }
  }

  function setVideoStatus(slide, message, visible) {
    var status = slide && slide.querySelector('.reel-media-status');
    if (!status) return;
    status.textContent = message || '';
    status.hidden = !visible;
  }

  function showPlaybackFallback(slide, retry) {
    if (!isReelOpen() || slide !== activeSlide) return;
    var btn = slide.querySelector('.reel-playback-btn');
    if (!btn) return;
    btn.classList.toggle('is-play', !retry);
    btn.setAttribute('aria-label', retry ? '重试播放视频' : '播放视频');
    btn.hidden = false;
    setVideoStatus(slide, '', false);
  }

  function playSlideVideo(slide) {
    if (!slide || slide !== activeSlide || document.hidden || profileOpen || profileRevealing) return;
    var video = slide._reelVideo;
    if (!video) return;
    if (video.error) video.load();
    var playback = slide.querySelector('.reel-playback-btn');
    if (document.activeElement === playback) container.focus({ preventScroll: true });
    playback.hidden = true;
    video.muted = reelMuted;
    if (video.readyState < 2) setVideoStatus(slide, '正在加载视频…', true);
    var generation = reelGeneration;
    var playing;
    try {
      playing = window.MediaRuntime ? MediaRuntime.safePlay(video) : video.play();
    } catch (err) {
      showPlaybackFallback(slide, true);
      return;
    }
    if (playing && typeof playing.then === 'function') {
      playing.then(function () {
        if (generation !== reelGeneration || !isReelOpen() || slide !== activeSlide) return;
        var btn = slide.querySelector('.reel-playback-btn');
        if (btn) {
          if (video.paused) return;
          btn.hidden = true;
        }
        if (!window.MediaRuntime) setVideoStatus(slide, '', false);
      }).catch(function (err) {
        if (err && err.name === 'AbortError') return;
        if (generation !== reelGeneration || !isReelOpen() || slide !== activeSlide) return;
        showPlaybackFallback(slide, !err || err.name !== 'NotAllowedError');
      });
    }
  }

  // ── DOM 就绪后绑定按钮 ─────────────────────────────────────────
  document.addEventListener('DOMContentLoaded', function () {
    initDOMRefs();
    if (new URLSearchParams(window.location.search).get('view') === 'profile') profileEntryUid = reelUserId();
    if (new URLSearchParams(window.location.search).get('view') === 'reel') reelStartPost = consumeStartPost(reelUserId());
    if (profileEntryUid) {
      window.addEventListener('pageshow', function (event) {
        if (event.persisted) profileClosing = false;
      });
    }
    bindProfileEvents();
    resetProfileImmediate();
    bindReelSettleEvents();
    bindReelVideoFit();
    bindVisibilityLifecycle();
    bindReelGesture();

    var openBtn = document.getElementById('reel-open-btn');
    if (openBtn) openBtn.addEventListener('click', openReel);
    if (settingsBtn) settingsBtn.addEventListener('click', openSettings);
    if (settingsCloseBtn) settingsCloseBtn.addEventListener('click', closeSettings);
    if (settingsPanel) {
      settingsPanel.addEventListener('pointerdown', function (e) { settingsBackdropPressed = e.target === settingsPanel; });
      settingsPanel.addEventListener('pointercancel', function () { settingsBackdropPressed = false; });
      settingsPanel.addEventListener('click', function (e) {
        if (e.target === settingsPanel && (settingsBackdropPressed || typeof PointerEvent !== 'function')) closeSettings();
        settingsBackdropPressed = false;
      });
      settingsPanel.addEventListener('close', function () {
        if (!settingsAreOpen() && settingsBackground) finishSettingsClose();
      });
      document.addEventListener('focusin', function (e) {
        if (settingsAreOpen() && !settingsPanel.contains(e.target)) settingsCloseBtn.focus({ preventScroll: true });
      });
    }
    if (autoplayToggle) autoplayToggle.addEventListener('change', function () { setAutoAdvance(autoplayToggle.checked); });
    if (mutedToggle) mutedToggle.addEventListener('change', function () { if (mutedToggle.checked !== reelMuted) toggleMute(); });
    document.addEventListener('keydown', handleSettingsKeydown);
    document.addEventListener('keydown', handleReelKeydown);
    window.addEventListener('resize', handleViewportResize, { passive: true });
    window.addEventListener('orientationchange', handleViewportResize, { passive: true });
    if (window.visualViewport) window.visualViewport.addEventListener('resize', handleViewportResize, { passive: true });

    if (overlay) {
      // 原生 dialog 的关闭（含 Esc / 返回手势 / close()）统一在此清理
      overlay.addEventListener('close', function () {
        if (!overlay.open) finishReelClose();
      });
    }

    // 所有设备统一进入 Reel；桌面端由 desktop.css 调整为媒体列 + 信息栏布局。
    if (overlay && overlay.hasAttribute('data-reel-auto-open')) {
      openReel();
    }
  });
})();
