/* Reel 的本机标记、媒体分享和进度条。播放和媒体释放仍由 reel.js 管理。 */
(function () {
  'use strict';
  var storeKey = 'reel-marks-v1';
  var labels = { liked: '喜欢', saved: '收藏' };
  var toastTimer;
  var icons = {
    liked: '<path d="M12 22C9.6 20.2 1 14.6 1 8.3 1 2.2 8 .1 12 5.3 16 .1 23 2.2 23 8.3 23 14.6 14.4 20.2 12 22Z"/>',
    saved: '<path d="M10.8 2a1.35 1.35 0 0 1 2.4 0l2.7 5.55 6.05.88a1.33 1.33 0 0 1 .74 2.28l-4.38 4.28 1.04 6.04a1.34 1.34 0 0 1-1.94 1.4L12 19.57l-5.42 2.86a1.34 1.34 0 0 1-1.94-1.4l1.04-6.04-4.38-4.28a1.33 1.33 0 0 1 .74-2.28l6.05-.88Z"/>',
    share: '<path d="M14 3a1 1 0 0 1 1.65-.76l7.06 6.85a1.28 1.28 0 0 1 0 1.82l-7.06 6.85A1 1 0 0 1 14 17v-3C7 14 4.2 17 2.6 20.2c-.46.88-1.65.54-1.6-.48C1.5 11 6 6.7 14 6Z"/>',
    sound: '<path d="M2 8h4l6-5v18l-6-5H2z"/><path class="wave" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" d="M16 8q3.5 4 0 8m3-11q6 7 0 14"/><path class="silent" stroke="currentColor" stroke-width="2" stroke-linecap="round" d="m16 9 6 6m-6 0 6-6"/>'
  };

  function toast(text) {
    var el = document.getElementById('reel-toast');
    clearTimeout(toastTimer);
    el.textContent = text;
    el.hidden = false;
    toastTimer = setTimeout(function () { el.hidden = true; }, 1500);
  }

  // Keep only marked posts, not browsing history. Never replay arbitrary URLs from storage.
  function readMarks() {
    var stored = localStorage.getItem(storeKey);
    var items;
    try { items = JSON.parse(stored); } catch (err) { return []; }
    if (!Array.isArray(items)) return [];
    return items.filter(function (item) {
      var p = item && item.post;
      return p && /^\d+$/.test(p.uid) && Array.isArray(p.media) && p.media.length && p.media.every(function (m) {
        return m && ['image', 'video'].includes(m.type) && m.url &&
          [m.url, m.poster, m.poster_url, m.thumbnail].every(function (src) {
            if (!src) return true;
            var prefix = '/media/' + p.uid + '/';
            return typeof src === 'string' && src.startsWith(prefix) && new URL(src, location.href).pathname.startsWith(prefix);
          });
      });
    });
  }

  var marks = [];
  function reloadMarks() {
    try { marks = readMarks(); } catch (err) { marks = []; }
  }
  reloadMarks();

  function key(post) { return post.uid + ':' + (post.aweme_id || post.media[0].url); }

  function collection(view) {
    return marks.filter(function (entry) { return entry[view]; })
      .sort(function (a, b) { return b[view] - a[view]; })
      .map(function (entry) { return entry.post; });
  }

  function syncMarks(rail) {
    var item = marks.find(function (entry) { return key(entry.post) === rail.dataset.work; });
    Object.keys(labels).forEach(function (kind) {
      rail.querySelector('.action-' + kind).setAttribute('aria-pressed', !!(item && item[kind]));
    });
  }

  function syncAll() {
    document.querySelectorAll('.reel-actions').forEach(syncMarks);
  }
  window.addEventListener('storage', function (e) {
    if (!e.key || e.key === storeKey) { reloadMarks(); syncAll(); }
  });
  window.addEventListener('pageshow', function (e) {
    if (e.persisted) { reloadMarks(); syncAll(); }
  });

  function mark(post, kind, onlyAdd) {
    try {
      var items = readMarks();
      var index = items.findIndex(function (entry) { return key(entry.post) === key(post); });
      var item = index < 0 ? { post: { ...post } } : items.splice(index, 1)[0];
      delete item.post.avatar_url;
      item[kind] = onlyAdd || !item[kind] ? Date.now() : 0;
      if (item.liked || item.saved) items.push(item);
      localStorage.setItem(storeKey, JSON.stringify(items));
      marks = items;
      syncAll();
      if (!onlyAdd) toast(item[kind] ? '已加入本机' + labels[kind] : '已取消' + labels[kind]);
      return true;
    } catch (err) {
      toast('无法保存，请检查浏览器存储空间和权限');
      return false;
    }
  }

  async function share(slide) {
    var media = slide._reelVideo;
    var track = slide.querySelector('.reel-img-track');
    if (track) {
      var index = Math.round(track.scrollLeft / Math.max(track.clientWidth, 1));
      media = track.children[Math.max(0, Math.min(index, track.children.length - 1))].querySelector('img');
    }
    if (!media || !media.dataset.reelSrc) return;
    var url = new URL(media.dataset.reelSrc, location.href).href;
    try {
      if (navigator.share) { await navigator.share({ url: url }); return; }
    } catch (err) { if (err.name === 'AbortError') return; }
    try {
      if (navigator.clipboard) {
        await navigator.clipboard.writeText(url);
        toast('已复制当前媒体链接');
        return;
      }
    } catch (err) { /* HTTP or clipboard permission denied: offer manual copy. */ }
    window.prompt('复制当前媒体链接', url);
  }

  function buildActions(slide, post, avatar, toggleMute) {
    var rail = document.createElement('div');
    rail.className = 'reel-actions';
    rail.dataset.work = key(post);
    rail.appendChild(avatar);
    function action(kind, label, onClick) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'action-' + kind;
      btn.tabIndex = -1;
      btn.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true">' + icons[kind] + '</svg>';
      if (label) btn.appendChild(document.createTextNode(label));
      btn.addEventListener('click', onClick);
      rail.appendChild(btn);
      return btn;
    }
    Object.keys(labels).forEach(function (kind) {
      action(kind, labels[kind], function () { mark(post, kind); }).title = '本机' + labels[kind];
    });
    action('share', '分享', function () { share(slide); }).title = '分享当前媒体链接';
    if (slide.dataset.type === 'video') action('sound', '', toggleMute);
    syncMarks(rail);
    slide.appendChild(rail);
  }

  function doubleTap(slide, post, x, y) {
    if (!mark(post, 'liked', true)) return;
    if (!slide.animate || !window.matchMedia || matchMedia('(prefers-reduced-motion: reduce)').matches) { toast('已喜欢'); return; }
    var rect = slide.getBoundingClientRect();
    var heart = document.createElement('span');
    heart.className = 'reel-heart';
    heart.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true">' + icons.liked + '</svg>';
    heart.style.left = (x - rect.left) + 'px';
    heart.style.top = (y - rect.top) + 'px';
    slide.appendChild(heart);
    var animation = heart.animate([
      { transform: 'scale(.35) rotate(-16deg)', opacity: 0 },
      { transform: 'scale(1.1) rotate(-12deg)', opacity: 1, offset: .28 },
      { transform: 'translateY(-48px) scale(1.3) rotate(-8deg)', opacity: 0 }
    ], { duration: 620, easing: 'ease-out' });
    animation.onfinish = animation.oncancel = function () { heart.remove(); };
  }

  function time(seconds) {
    return Math.floor(seconds / 60) + ':' + String(Math.floor(seconds % 60)).padStart(2, '0');
  }

  var progressResets = new WeakMap();
  var progressHideDelay = 3000;

  function resetProgress(slide) {
    var reset = progressResets.get(slide);
    if (reset) reset();
  }

  function bindProgress(slide, video) {
    var box = document.createElement('div');
    box.className = 'reel-progress';
    box.innerHTML = '<input type="range" min="0" step="0.1" value="0" aria-label="播放进度" tabindex="-1"><span aria-hidden="true"></span>';
    var range = box.firstChild;
    var preview = box.lastChild;
    var pointer = null;
    var pointerChanged = false;
    var hideTimer;

    function reveal() {
      clearTimeout(hideTimer);
      box.classList.add('is-visible');
    }
    function hideAfterDelay() {
      clearTimeout(hideTimer);
      hideTimer = setTimeout(function () { box.classList.remove('is-visible'); }, progressHideDelay);
    }
    function paint(value) {
      range.style.setProperty('--played', (value / video.duration * 100) + '%');
      preview.textContent = time(value) + ' / ' + time(video.duration);
      range.setAttribute('aria-valuetext', preview.textContent);
    }
    function update() {
      box.hidden = !(video.duration > 0 && isFinite(video.duration));
      if (box.hidden || pointer !== null) return;
      range.max = video.duration;
      range.value = video.currentTime;
      paint(video.currentTime);
    }
    function seek() {
      var target = range.valueAsNumber;
      if (!box.hidden && Number.isFinite(target) && target !== video.currentTime) video.currentTime = target;
    }
    function stopPointer() {
      pointer = null;
      pointerChanged = false;
      box.classList.remove('is-scrubbing');
      window.removeEventListener('pointerup', finishPointer, true);
      window.removeEventListener('pointercancel', finishPointer, true);
      window.removeEventListener('blur', reset);
    }
    function finishPointer(event) {
      if (event.pointerId !== pointer) return;
      // Some WebKit touch ranges emit input without a final change event.
      if (event.type === 'pointerup' && pointerChanged) seek();
      stopPointer();
      if (event.type === 'pointercancel') update();
      hideAfterDelay();
    }
    function reset() {
      stopPointer();
      clearTimeout(hideTimer);
      box.classList.remove('is-visible');
      update();
    }
    range.addEventListener('pointerdown', function (event) {
      if (event.button !== 0 || pointer !== null || box.hidden) return;
      pointer = event.pointerId;
      box.classList.add('is-scrubbing');
      reveal();
      window.addEventListener('pointerup', finishPointer, true);
      window.addEventListener('pointercancel', finishPointer, true);
      window.addEventListener('blur', reset);
    });
    range.addEventListener('input', function () {
      if (box.hidden) return;
      reveal();
      paint(range.valueAsNumber);
      if (pointer !== null) pointerChanged = true;
      else hideAfterDelay();
    });
    range.addEventListener('change', function () {
      if (pointer === null) seek();
      else pointerChanged = true;
    });
    video.addEventListener('emptied', reset);
    video.addEventListener('durationchange', update);
    video.addEventListener('timeupdate', update);
    progressResets.set(slide, reset);
    update();
    slide.appendChild(box);
  }

  window.ReelControls = { collection: collection, buildActions: buildActions, doubleTap: doubleTap, bindProgress: bindProgress, resetProgress: resetProgress };
})();
