/**
 * iycms-go 前台原生 JS
 * 功能：主题切换、搜索、轮播初始化、图片兜底、回到顶部
 */
(function () {
  'use strict';

  // ========== 主题切换 ==========
  var THEME_KEY = 'iycms_theme';
  function getTheme() {
    return localStorage.getItem(THEME_KEY) || 'white';
  }
  function setTheme(theme) {
    localStorage.setItem(THEME_KEY, theme);
    var cssLink = document.getElementById('theme-css');
    if (cssLink) {
      var v = cssLink.href.indexOf('?') > -1 ? cssLink.href.split('?')[1] : '';
      cssLink.href = '/vendor/mxpro/' + (theme === 'black' ? 'black' : 'white') + '.css' + (v ? '?' + v : '');
    }
    document.documentElement.setAttribute('data-theme', theme);
    document.body.classList.toggle('black', theme === 'black');
    document.body.classList.toggle('white', theme === 'white');
    // 更新切换按钮文字
    var btns = document.querySelectorAll('.theme-switch-btn');
    btns.forEach(function (btn) {
      var icon = btn.querySelector('i');
      if (icon) {
        icon.className = theme === 'white' ? 'iconfont icon-yejian' : 'iconfont icon-rijian';
      }
      var tip = btn.closest('.fixedGroup-item');
      if (tip) {
        var txt = tip.querySelector('.txt');
        if (txt) txt.textContent = theme === 'white' ? '切换深色外观' : '切换浅色外观';
      }
    });
  }
  // 初始化主题
  setTheme(getTheme());
  // 绑定点击事件
  document.addEventListener('click', function (e) {
    var btn = e.target.closest('.theme-switch-btn, .theme-switch-btn *');
    if (btn) {
      e.preventDefault();
      setTheme(getTheme() === 'white' ? 'black' : 'white');
    }
  });

  // ========== 观看历史下拉 ==========
  (function () {
    var host = document.querySelector('.header-op-history');
    if (!host) return;
    var drop = host.closest('.drop');
    var itemsEl = drop ? drop.querySelector('.historical') : null;
    if (!itemsEl) return;
    function esc(s) {
      return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
        return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
      });
    }
    fetch('/api/vod/history?limit=10').then(function (r) { return r.json(); }).then(function (res) {
      var items = res && res.code === 0 ? res.data : [];
      var html = '';
      if (items && items.length) {
        for (var i = 0; i < items.length; i++) {
          var it = items[i];
          var ep = it.ep_name || '';
          html += '<li class="drop-item drop-item-content"><a href="/play/' + it.vod_id + '.html?from=' + it.from_idx + '&nid=' + it.nid + '" title="' + esc(it.vod_name) + '" class="drop-item-link"><span>' + esc(ep) + '</span>' + esc(it.vod_name) + '</a></li>';
        }
      } else {
        html = '<li class="drop-item drop-item-content nolist"><div class="drop-prompt">暂无观看影片的记录</div></li>';
      }
      itemsEl.insertAdjacentHTML('beforeend', html);
    }).catch(function () { /* ignore */ });
  })();

  // ========== 搜索表单 ==========
  document.addEventListener('submit', function (e) {
    var form = e.target.closest('form[name="search"]');
    if (form) {
      e.preventDefault();
      var input = form.querySelector('.search-input');
      var wd = input ? input.value.trim() : '';
      if (wd) {
        window.location.href = '/search.html?wd=' + encodeURIComponent(wd);
      }
    }
  });

  // ========== 图片加载失败兜底 ==========
  document.addEventListener('error', function (e) {
    var img = e.target;
    if (img.tagName === 'IMG' && !img.getAttribute('data-nopic')) {
      try {
        img.setAttribute('data-nopic', '1');
        img.style.background = '#e9ecef';
      } catch (ex) { /* ignore */ }
    }
  }, true);

  // ========== 回到顶部 ==========
  var retopBtn = document.querySelector('.fixedGroup .retop');
  function checkScroll() {
    var show = window.scrollY > 100;
    if (retopBtn) retopBtn.classList.toggle('show', show);
    // sidebar 背景
    var sidebar = document.querySelector('.sidebar');
    if (sidebar) sidebar.classList.toggle('sidebar-bg', show);
    var navbar = document.querySelector('.navbar');
    if (navbar) navbar.classList.toggle('open', show);
    var sideOp = document.querySelector('.side-op');
    if (sideOp) sideOp.classList.toggle('open', show);
  }
  window.addEventListener('scroll', checkScroll, { passive: true });
  checkScroll();

  document.addEventListener('click', function (e) {
    if (e.target.closest('.fixedGroup .retop')) {
      window.scrollTo({ top: 0, behavior: 'smooth' });
    }
  });

  // ========== Swiper 轮播初始化 (双轮播联动: 大图 swiper-big + 右侧小图 swiper-small) ==========
  function initSwiper() {
    if (typeof Swiper === 'undefined') return;
    var bigEl = document.querySelector('.swiper-big');
    if (!bigEl) return;
    var smallEl = document.querySelector('.swiper-small');
    var swiper2 = null;
    if (smallEl) {
      swiper2 = new Swiper(smallEl, {
        loop: true,
        allowTouchMove: false,
        navigation: {
          nextEl: '.swiper-button-next',
          prevEl: '.swiper-button-prev',
        },
        pagination: {
          el: '.swiper-pagination',
          clickable: true,
        },
      });
    }
    new Swiper(bigEl, {
      loop: true,
      autoplay: { delay: 5000, disableOnInteraction: false },
      effect: 'slide',
      speed: 600,
      navigation: {
        nextEl: '.swiper-button-next',
        prevEl: '.swiper-button-prev',
      },
      pagination: {
        el: '.swiper-pagination',
        clickable: true,
      },
      on: {
        slideChangeTransitionStart: function () {
          if (swiper2) swiper2.slideTo(this.activeIndex);
        },
      },
    });
  }
  // 等待 Swiper 加载
  if (document.readyState === 'complete') {
    initSwiper();
  } else {
    window.addEventListener('load', initSwiper);
  }

  // ========== 选集播放源下拉交互 (mxone module-tab) ==========
  document.addEventListener('click', function (e) {
    // 打开下拉面板
    var tabName = e.target.closest('.module-tab .module-tab-name');
    if (tabName) {
      var tab = tabName.closest('.module-tab');
      tab.classList.add('module-tab-drop');
      var items = tab.querySelector('.module-tab-items');
      if (items) items.style.visibility = 'visible';
      var box = tab.querySelector('.module-tab-items-box');
      if (box) box.style.display = '';
      return;
    }
    // 关闭下拉面板
    if (e.target.closest('.shortcuts-mobile-overlay, .close-drop')) {
      var drop = document.querySelector('.module-tab.module-tab-drop');
      if (drop) {
        drop.classList.remove('module-tab-drop');
        var items = drop.querySelector('.module-tab-items');
        if (items) items.style.visibility = '';
        var box = drop.querySelector('.module-tab-items-box');
        if (box) box.style.display = 'none';
      }
      return;
    }
    // 详情页: div 型 tab-item 点击 → 切换选集面板
    var item = e.target.closest('.module-tab-item.tab-item');
    if (item && item.tagName === 'DIV') {
      var moduleEl = item.closest('.module');
      if (moduleEl) {
        var tabItems = moduleEl.querySelectorAll('.module-tab .module-tab-item.tab-item');
        var idx = Array.prototype.indexOf.call(tabItems, item);
        if (idx > -1) {
          tabItems.forEach(function (el) { el.classList.remove('active'); });
          item.classList.add('active');
          var panels = moduleEl.querySelectorAll('.module-list.tab-list');
          panels.forEach(function (el) { el.classList.remove('active'); });
          if (panels[idx]) panels[idx].classList.add('active');
        }
      }
      // 更新下拉按钮显示值
      var val = item.getAttribute('data-dropdown-value');
      var tab = item.closest('.module-tab');
      if (tab && val) {
        var valueEl = tab.querySelector('.module-tab-value');
        if (valueEl) valueEl.textContent = val;
      }
      // 关闭下拉
      var drop = item.closest('.module-tab.module-tab-drop');
      if (drop) {
        drop.classList.remove('module-tab-drop');
        var itemsEl = drop.querySelector('.module-tab-items');
        if (itemsEl) itemsEl.style.visibility = '';
        var boxEl = drop.querySelector('.module-tab-items-box');
        if (boxEl) boxEl.style.display = 'none';
      }
    }
  });

  // ========== 移动端搜索展开 ==========
  document.addEventListener('click', function (e) {
    if (e.target.closest('.header-op-search')) {
      var searchBox = document.querySelector('.searchbar-main');
      if (searchBox) searchBox.classList.toggle('active');
    }
    var cancelBtn = e.target.closest('.cancel-btn');
    if (cancelBtn) {
      var searchBox = document.querySelector('.searchbar-main');
      if (searchBox) searchBox.classList.remove('active');
    }
  });

})();
