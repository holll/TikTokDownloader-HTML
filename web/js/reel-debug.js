// Optional, read-only diagnostics; the server includes this only on opted-in Reel pages.
(function () {
  'use strict';

  var overlay = document.getElementById('reel-overlay');
  var container = document.getElementById('reel-container');
  var settings = document.getElementById('reel-settings-panel');
  var tab = overlay && overlay.querySelector('.reel-tab-bar');
  if (!container || !tab) return;

  var panel = document.createElement('pre');
  panel.id = 'reel-debug-metrics';
  panel.hidden = true;
  panel.setAttribute('aria-hidden', 'true');
  panel.style.cssText = 'position:absolute;z-index:40;top:calc(50px + env(safe-area-inset-top, 0px));left:max(8px, env(safe-area-inset-left, 0px));right:max(8px, env(safe-area-inset-right, 0px));max-width:34rem;margin:0;padding:6px 8px;border-radius:6px;background:#111e;color:#fff;font:600 12px/1.4 monospace;white-space:pre-wrap;overflow-wrap:anywhere;pointer-events:none;';
  overlay.appendChild(panel);

  var timer = 0;
  var viewport = window.visualViewport;
  function fmt(n) { return Number.isFinite(n) ? String(Math.round(n * 10) / 10) : '—'; }
  function size(w, h) { return fmt(w) + '×' + fmt(h); }

  function update() {
    timer = 0;
    if (document.hidden || !(overlay.open || overlay.classList.contains('active')) ||
        overlay.classList.contains('reel-profile-open') || (settings && settings.hasAttribute('open'))) {
      panel.hidden = true;
      return;
    }
    var slide = container.querySelector('.reel-slide:not([aria-hidden="true"])');
    var tabRect = tab.getBoundingClientRect();
    var lines = [
      'Reel 诊断 · CSS px',
      '视口 ' + size(innerWidth, innerHeight) + ' | 可视 Y ' + (viewport ? fmt(viewport.offsetTop) + '–' + fmt(viewport.offsetTop + viewport.height) : '0–' + fmt(innerHeight)),
      'Tab 高 ' + fmt(tabRect.height) + ' | 起点 Y ' + fmt(tabRect.top) + ' | 安全区 ' + getComputedStyle(tab).paddingBottom,
      '滚动框高 ' + fmt(container.clientHeight) + ' | 滚动 Y ' + fmt(container.scrollTop)
    ];
    if (slide) {
      var info = slide.querySelector('.reel-info');
      var track = slide.querySelector('.reel-img-track');
      var media = slide.querySelector('video');
      if (!media && track && track.clientWidth) {
        var item = track.children[Math.round(track.scrollLeft / track.clientWidth)];
        media = item && item.querySelector('img');
      }
      lines.push('作品 ' + (Number(slide.dataset.idx) + 1) + ' | ' + (track ? '图集' : '视频') + ' | 页顶 Y ' + fmt(slide.getBoundingClientRect().top));
      if (media) {
        var rect = media.getBoundingClientRect();
        var isVideo = media.tagName === 'VIDEO';
        var w = isVideo ? media.videoWidth : media.naturalWidth;
        var h = isVideo ? media.videoHeight : media.naturalHeight;
        var style = getComputedStyle(media);
        // Reel uses centered contain for videos. The current gallery image follows its intrinsic size.
        var paintBottom = NaN;
        if (w && h) {
          if (!isVideo) paintBottom = rect.bottom;
          else if (style.objectFit === 'contain' && style.objectPosition === '50% 50%') {
            paintBottom = rect.top + (rect.height + Math.min(rect.height, rect.width * h / w)) / 2;
          }
        }
        lines.push('原始 ' + (w && h ? size(w, h) : '—') + ' | 布局 ' + size(media.offsetWidth, media.offsetHeight));
        lines.push('媒体底 Y ' + fmt(rect.bottom) + ' | 盒重叠 ' + fmt(Math.max(0, rect.bottom - tabRect.top)));
        lines.push('画面底 Y (估算) ' + fmt(paintBottom) + ' | 重叠 ' + fmt(Math.max(0, paintBottom - tabRect.top)));
      }
      if (info) {
        var desc = info.querySelector('.reel-desc');
        lines.push('文案底 Y ' + fmt((desc || info).getBoundingClientRect().bottom));
      }
    }
    var text = lines.join('\n');
    if (panel.textContent !== text) panel.textContent = text;
    panel.hidden = false;
  }

  function schedule() {
    if (!timer) timer = window.setTimeout(update, 100);
  }
  // Capture also observes nested gallery scrolls and non-bubbling media events.
  ['scroll', 'load', 'loadedmetadata', 'resize', 'emptied', 'error'].forEach(function (type) {
    container.addEventListener(type, schedule, { capture: true, passive: true });
  });
  window.addEventListener('resize', schedule, { passive: true });
  window.addEventListener('pageshow', schedule);
  document.addEventListener('visibilitychange', schedule);
  if (viewport) {
    viewport.addEventListener('resize', schedule, { passive: true });
    viewport.addEventListener('scroll', schedule, { passive: true });
  }
  var observer = new MutationObserver(schedule);
  observer.observe(overlay, { attributes: true, attributeFilter: ['open', 'class', 'style'] });
  if (settings) observer.observe(settings, { attributes: true, attributeFilter: ['open'] });
  observer.observe(container, { childList: true, subtree: true, attributes: true, attributeFilter: ['aria-hidden'] });
  schedule();
}());
