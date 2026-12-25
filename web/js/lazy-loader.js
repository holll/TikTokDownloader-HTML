/* ── Lazy Loader + Video Manager  ────────────────────────────
   使用 IntersectionObserver 实现图片/视频延迟加载，
   以及视频互斥播放 + 离开视口自动暂停。
   用法：initLazyLoad(root?) — root 默认为 document
   ────────────────────────────────────────────────────────── */
(function () {
  'use strict';

  function isConnected(node) {
    if (!node) return false;
    if (typeof node.isConnected === 'boolean') return node.isConnected;
    return document.documentElement.contains(node);
  }

  // ── 视频互斥播放：全局追踪当前正在播放的视频 ────────────────
  var _activeVideo = null;
  var _observedVideos = new Set();

  function pauseActiveVideo() {
    if (_activeVideo && !_activeVideo.paused) {
      _activeVideo.pause();
    }
    _activeVideo = null;
  }

  function setActiveVideo(video) {
    if (_activeVideo === video) return;
    pauseActiveVideo();
    _activeVideo = video;
  }

  // ── 视频可见性 Observer：离开视口自动暂停 ─────────────────
  var _videoObserver = null;

  function ensureVideoObserver() {
    if (_videoObserver) return _videoObserver;
    if (!('IntersectionObserver' in window)) return null;

    _videoObserver = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        var video = entry.target;
        if (entry.isIntersecting) {
          var deferredSrc = video.getAttribute('data-media-src');
          if (deferredSrc && !video.getAttribute('src')) {
            video.setAttribute('src', deferredSrc);
            video.load();
          }
          return;
        }
        // Reel 作者主页的封面是可回滑浏览的缩略图：暂停但保留 src，避免反复加载。
        if (!video.paused) video.pause();
        if (_activeVideo === video) _activeVideo = null;
        var profilePreview = video.closest && video.closest('.reel-profile-grid');
        if (profilePreview) {
          var viewportHeight = window.innerHeight || document.documentElement.clientHeight || 0;
          var rect = entry.boundingClientRect;
          var keepDistance = Math.max(1, viewportHeight) * 3;
          if (rect.bottom > -keepDistance && rect.top < viewportHeight + keepDistance) return;
        }
        var currentSrc = video.getAttribute('src');
        if (currentSrc) {
          video.setAttribute('data-media-src', currentSrc);
          video.removeAttribute('src');
          try { video.load(); } catch (err) {}
        }
      });
    }, {
      threshold: 0.1  // 至少 10% 可见才算在视口中
    });
    return _videoObserver;
  }

  function watchVideoVisibility(video) {
    var observer = ensureVideoObserver();
    if (!observer) return;
    if (_observedVideos.has(video)) return;
    _observedVideos.add(video);
    observer.observe(video);
  }

  function unwatchVideoVisibility(video) {
    if (!_observedVideos.has(video)) return;
    _observedVideos.delete(video);
    if (_videoObserver) {
      _videoObserver.unobserve(video);
    }
  }

  // ── 给所有 video 绑定互斥播放事件 ──────────────────────────
  function bindVideoExclusive(video) {
    if (!video._exclusiveBound) {
      video._exclusiveBound = true;

      video.addEventListener('play', function () {
        setActiveVideo(video);
      });

      video.addEventListener('pause', function () {
        if (_activeVideo === video) {
          _activeVideo = null;
        }
      });

      video.addEventListener('ended', function () {
        if (_activeVideo === video) {
          _activeVideo = null;
        }
      });
    }

    // 监听视频离开视口
    watchVideoVisibility(video);
  }

  // ── 作者主页图片资源窗口 ───────────────────────────────────
  var _imageObserver = null;
  var _observedImages = new Set();

  function ensureImageObserver() {
    if (_imageObserver) return _imageObserver;
    if (!('IntersectionObserver' in window)) return null;
    var profileRoot = document.getElementById('reel-profile-scroll');
    _imageObserver = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        var image = entry.target;
        if (entry.isIntersecting) {
          var deferredSrc = image.getAttribute('data-media-src');
          if (deferredSrc && !image.getAttribute('src')) image.setAttribute('src', deferredSrc);
          return;
        }
        var viewportHeight = window.innerHeight || document.documentElement.clientHeight || 0;
        var rect = entry.boundingClientRect;
        var keepDistance = Math.max(1, viewportHeight) * 3;
        if (rect.bottom > -keepDistance && rect.top < viewportHeight + keepDistance) return;
        var currentSrc = image.getAttribute('src');
        if (currentSrc) {
          image.setAttribute('data-media-src', currentSrc);
          image.removeAttribute('src');
        }
      });
    }, { root: profileRoot, threshold: 0.01 });
    return _imageObserver;
  }

  function watchImageVisibility(image) {
    var observer = ensureImageObserver();
    if (!observer || _observedImages.has(image)) return;
    _observedImages.add(image);
    observer.observe(image);
  }

  function unwatchImageVisibility(image) {
    if (!_observedImages.has(image)) return;
    _observedImages.delete(image);
    if (_imageObserver) _imageObserver.unobserve(image);
  }

  // ── 懒加载核心 ─────────────────────────────────────────────
  var _lazyObserver = null;
  var _observed = new Set();

  function loadElement(el) {
    var src = el.getAttribute('data-src');
    if (!src) return;
    el.setAttribute('src', src);
    el.removeAttribute('data-src');

    // 记录可恢复地址；离屏后会移除 src，回到视口时恢复。
    if (el.tagName === 'VIDEO') {
      el.setAttribute('data-media-src', src);
      if (el.dataset.poster) {
        el.setAttribute('poster', el.dataset.poster);
      }
      el.load();
      // 绑定互斥播放 + 可见性检测
      bindVideoExclusive(el);
    } else if (el.tagName === 'IMG' && el.closest && el.closest('.reel-profile-grid')) {
      el.setAttribute('data-media-src', src);
      watchImageVisibility(el);
    }
  }

  function ensureLazyObserver() {
    if (_lazyObserver) return _lazyObserver;
    if (!('IntersectionObserver' in window)) return null;

    _lazyObserver = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (!entry.isIntersecting) return;
        var target = entry.target;
        // 回调即表示已加载，先解除观察避免重复触发
        if (_observed.has(target)) {
          _observed.delete(target);
          _lazyObserver.unobserve(target);
        }
        if (!isConnected(target)) return;
        loadElement(target);
      });
    }, {
      rootMargin: '200px 0px'  // 进入视口前 200px 就开始加载
    });
    // 兼容旧的全局调试/扩展访问
    window.__lazyObserver = _lazyObserver;
    return _lazyObserver;
  }

  function observeLazyNode(el) {
    if (!el || el.nodeType !== 1 || !el.hasAttribute('data-src')) return;

    var observer = ensureLazyObserver();
    if (!observer) {
      // 无 IntersectionObserver：立即加载，动态追加的图片/视频同样生效
      loadElement(el);
      return;
    }
    if (_observed.has(el)) return;
    _observed.add(el);
    observer.observe(el);
  }

  function unobserveLazyNode(el) {
    if (!_observed.has(el)) return;
    _observed.delete(el);
    if (_lazyObserver) {
      _lazyObserver.unobserve(el);
    }
  }

  // ── DOM 变动：新节点只 observe 一次，移除节点清理观察 ──────
  var _domObserver = null;

  function cleanupRemovedTree(node) {
    if (!node || node.nodeType !== 1 || isConnected(node)) return;

    unobserveLazyNode(node);
    if (_observedVideos.has(node)) {
      unwatchVideoVisibility(node);
      if (_activeVideo === node) _activeVideo = null;
    }

    if (node.querySelectorAll) {
      var lazyNodes = node.querySelectorAll('[data-src]');
      for (var i = 0; i < lazyNodes.length; i++) {
        unobserveLazyNode(lazyNodes[i]);
      }
      var videos = node.querySelectorAll('video');
      for (var j = 0; j < videos.length; j++) {
        if (_observedVideos.has(videos[j])) {
          unwatchVideoVisibility(videos[j]);
          if (_activeVideo === videos[j]) _activeVideo = null;
        }
      }
      var images = node.querySelectorAll('img');
      for (var k = 0; k < images.length; k++) {
        if (_observedImages.has(images[k])) unwatchImageVisibility(images[k]);
      }
    }
  }

  function scanAddedTree(node) {
    if (!node || node.nodeType !== 1) return;

    if (node.hasAttribute('data-src')) {
      observeLazyNode(node);
    }
    if (node.tagName === 'VIDEO' && node._exclusiveBound) {
      watchVideoVisibility(node);
    }

    if (node.querySelectorAll) {
      var lazyNodes = node.querySelectorAll('[data-src]');
      for (var i = 0; i < lazyNodes.length; i++) {
        observeLazyNode(lazyNodes[i]);
      }
      var videos = node.querySelectorAll('video');
      for (var j = 0; j < videos.length; j++) {
        // 只恢复已被本模块接管过的 video；不主动接管 reel 等外部视频
        if (videos[j]._exclusiveBound) {
          watchVideoVisibility(videos[j]);
        }
      }
    }
  }

  function ensureDomObserver() {
    if (_domObserver) return;
    if (!('MutationObserver' in window)) return;
    var target = document.documentElement || document;
    if (!target) return;

    _domObserver = new MutationObserver(function (mutations) {
      for (var i = 0; i < mutations.length; i++) {
        var mutation = mutations[i];
        var removed = mutation.removedNodes;
        for (var r = 0; r < removed.length; r++) {
          cleanupRemovedTree(removed[r]);
        }
        var added = mutation.addedNodes;
        for (var a = 0; a < added.length; a++) {
          scanAddedTree(added[a]);
        }
      }
    });
    try {
      _domObserver.observe(target, { childList: true, subtree: true });
    } catch (err) {
      _domObserver = null;
    }
  }

  // ── 统一初始化入口 ─────────────────────────────────────────
  function initLazyLoad(root) {
    var container = root || document;
    ensureDomObserver();

    // 先处理已经存在的 video（无 data-src，直接绑定事件）
    var existingVideos = container.querySelectorAll
      ? container.querySelectorAll('video:not([data-src])')
      : [];
    for (var v = 0; v < existingVideos.length; v++) {
      bindVideoExclusive(existingVideos[v]);
    }

    var elements = container.querySelectorAll
      ? container.querySelectorAll('[data-src]')
      : [];
    for (var i = 0; i < elements.length; i++) {
      observeLazyNode(elements[i]);
    }
    if (container.nodeType === 1 && container.hasAttribute &&
        container.hasAttribute('data-src')) {
      observeLazyNode(container);
    }
  }

  // 观察新添加的 DOM 元素（配合动态加载内容）
  function observeNewElements(container) {
    var scope = container || document;
    if (!scope || !scope.querySelectorAll) return;
    ensureDomObserver();

    var els = scope.querySelectorAll('[data-src]');
    for (var i = 0; i < els.length; i++) {
      observeLazyNode(els[i]);
    }
    if (scope.nodeType === 1 && scope.hasAttribute &&
        scope.hasAttribute('data-src')) {
      observeLazyNode(scope);
    }
  }

  window.initLazyLoad  = initLazyLoad;
  window.observeLazy   = observeNewElements;
})();
