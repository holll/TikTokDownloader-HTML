// Shared API, text, and avatar helpers for the author directory and Reel.
function renderUserAvatar(element, nickname, uid, avatarURL, options) {
  var name = String(nickname || uid || '').trim();
  var initial = String.fromCodePoint(name.codePointAt(0) || 63);
  element.textContent = /^[a-z]$/i.test(initial) ? initial.toUpperCase() : initial;
  element.classList.add('user-avatar');
  options = options || {};

  var sources = [];
  if (typeof avatarURL === 'string' && /^https:\/\//i.test(avatarURL)) {
    try {
      var cdn = new URL(avatarURL);
      if (cdn.protocol === 'https:' && cdn.hostname && !cdn.username && !cdn.password) sources.push(cdn.href);
    } catch (err) {}
  }
  if (typeof options.thumbnail === 'string' && /^\d+$/.test(uid)) {
    try {
      var thumbnail = new URL(options.thumbnail, location.origin);
      if (thumbnail.origin === location.origin && thumbnail.pathname.startsWith('/media/' + uid + '/')) sources.push(thumbnail.href);
    } catch (err) {}
  }

  function loadNext() {
    var src = sources.shift();
    if (!src) return;
    var image = document.createElement('img');
    image.alt = '';
    image.draggable = false;
    image.decoding = 'async';
    image.referrerPolicy = 'no-referrer';
    if (options.lazy) image.loading = 'lazy';
    if (options.lowPriority) image.setAttribute('fetchpriority', 'low');
    image.addEventListener('load', function () { image.classList.add('user-avatar-loaded'); }, { once: true });
    image.addEventListener('error', function () {
      if (image.parentNode !== element) return;
      image.remove();
      loadNext();
    }, { once: true });
    image.src = src;
    element.appendChild(image);
  }
  loadNext();
}

async function fetchJSON(url, options) {
  var res = await fetch(url, options);
  if (!res.ok) {
    var error = new Error('HTTP ' + res.status);
    error.status = res.status;
    throw error;
  }
  return res.json();
}

function escapeHTML(s) {
  if (!s) return '';
  return String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function listErrorMessage(err) {
  if (err instanceof TypeError) return '请检查网络连接后重试。';
  if (err && err.status === 404) return '找不到请求的内容，请返回重试。';
  return '暂时无法加载，请稍后重试。';
}

function highlightHashtags(text) {
  if (text == null || String(text).trim() === '') {
    return '<span class="no-description">（无描述）</span>';
  }
  var out = String(text)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
  return out.replace(
    /(#[\w\u4e00-\u9fff\u3040-\u309f\u30a0-\u30ff\uac00-\ud7af]+)/g,
    '<span class="hashtag">$1</span>'
  );
}
