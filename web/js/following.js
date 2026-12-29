(function () {
  'use strict';

  var search = document.getElementById('following-search');
  var status = document.getElementById('following-status');
  var retry = document.getElementById('following-retry');
  var list = document.getElementById('following-list');
  var authors = [];

  function render() {
    var query = search.value.trim().toLowerCase();
    var visible = 0;
    authors.forEach(function (author) {
      var match = author.text.indexOf(query) !== -1;
      author.row.hidden = !match;
      if (match) visible++;
    });
    if (!authors.length) status.textContent = '还没有存档作者。';
    else if (!visible) status.textContent = '没有匹配的作者。';
    else status.textContent = (query ? '找到 ' : '共 ') + visible + ' 位作者';
  }

  async function loadAuthors() {
    retry.hidden = true;
    search.disabled = true;
    status.textContent = '正在加载存档作者…';
    try {
      var users = await fetchJSON('/api/users');
      if (!Array.isArray(users)) throw new Error('Invalid authors response');
      var fragment = document.createDocumentFragment();
      authors = [];
      users.forEach(function (user) {
        if (!user || typeof user.uid !== 'string' || !/^\d+$/.test(user.uid)) return;
        var name = user.nickname || user.uid;
        var row = document.createElement('li');
        var link = document.createElement('a');
        link.href = '/user/' + encodeURIComponent(user.uid) + '?view=profile';
        // The profile page only needs to recognize navigation from this same-origin directory.
        link.referrerPolicy = 'same-origin';
        var avatar = document.createElement('div');
        avatar.className = 'following-avatar';
        avatar.setAttribute('aria-hidden', 'true');
        renderUserAvatar(avatar, name, user.uid, user.avatar_url, { lazy: true, thumbnail: user.first_thumb });
        link.appendChild(avatar);
        var nameEl = document.createElement('strong');
        nameEl.textContent = name;
        var meta = document.createElement('span');
        meta.textContent = 'UID ' + user.uid + ' · ' + (user.post_count || 0) + ' 条作品';
        link.appendChild(nameEl);
        link.appendChild(meta);
        row.appendChild(link);
        fragment.appendChild(row);
        authors.push({ row: row, text: (name + ' ' + user.uid).toLowerCase() });
      });
      list.textContent = '';
      list.appendChild(fragment);
      search.disabled = !authors.length;
      render();
      if (new URLSearchParams(location.search).get('search') === '1') search.focus({ preventScroll: true });
    } catch (err) {
      status.textContent = '无法加载存档作者。' + listErrorMessage(err);
      retry.hidden = false;
    }
  }

  search.addEventListener('input', render);
  retry.addEventListener('click', loadAuthors);
  loadAuthors();
})();
