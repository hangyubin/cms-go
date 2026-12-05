// 后台管理: 核心模块(全局状态/菜单页签/登录/仪表盘/工具函数)
// 模块工厂: 接收共享上下文 ctx, 返回自身数据与方法并挂载到 ctx 供其他模块使用
// 由 admin-app.js 按序组合进 Vue setup
function adminCore(ctx) {
  const { ref, computed, onMounted } = Vue;

  // 登录态存 sessionStorage: 关闭浏览器即失效, 需重新登录
  const token = ref(sessionStorage.getItem('iycms_token') || '');
  const adminName = ref(sessionStorage.getItem('iycms_name') || '');
  // 菜单分组
  // SVG 图标映射
  const svgMap = {
    '📊': '<svg viewBox="0 0 24 24"><path d="M3 13h8V3H3v10zm0 8h8v-6H3v6zm10 0h8V11h-8v10zm0-18v6h8V3h-8z"/></svg>',
    '📈': '<svg viewBox="0 0 24 24"><path d="M16 6l2.29 2.29-4.88 4.88-4-4L2 16.59 3.41 18l6-6 4 4 6.3-6.29L22 12V6z"/></svg>',
    '🎬': '<svg viewBox="0 0 24 24"><path d="M18 4l2 4h-3l-2-4h-2l2 4h-3l-2-4H8l2 4H7L5 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V4h-4z"/></svg>',
    '📂': '<svg viewBox="0 0 24 24"><path d="M10 4H4c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2h-8l-2-2z"/></svg>',
    '👤': '<svg viewBox="0 0 24 24"><path d="M12 12c2.21 0 4-1.79 4-4s-1.79-4-4-4-4 1.79-4 4 1.79 4 4 4zm0 2c-2.67 0-8 1.34-8 4v2h16v-2c0-2.66-5.33-4-8-4z"/></svg>',
    '📥': '<svg viewBox="0 0 24 24"><path d="M19 9h-4V3H9v6H5l7 7 7-7zM5 18v2h14v-2H5z"/></svg>',
    '🔄': '<svg viewBox="0 0 24 24"><path d="M17.65 6.35A7.96 7.96 0 0 0 12 4c-4.42 0-7.99 3.58-7.99 8s3.57 8 7.99 8c3.73 0 6.84-2.55 7.73-6h-2.08A5.99 5.99 0 0 1 12 18c-3.31 0-6-2.69-6-6s2.69-6 6-6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z"/></svg>',
    '▶️': '<svg viewBox="0 0 24 24"><path d="M8 5v14l11-7z"/></svg>',
    '💾': '<svg viewBox="0 0 24 24"><path d="M17 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14c1.1 0 2-.9 2-2V7l-4-4zm-5 16a3 3 0 1 1 0-6 3 3 0 0 1 0 6zm3-10H5V5h10v4z"/></svg>',
    '🔧': '<svg viewBox="0 0 24 24"><path d="M22.7 19l-9.1-9.1c.9-2.3.4-5-1.5-6.9-2-2-5-2.4-7.4-1.3L9 6 6 9 1.6 4.7C.4 7.1.9 10.1 2.9 12.1c1.9 1.9 4.6 2.4 6.9 1.5l9.1 9.1c.4.4 1 .4 1.4 0l2.3-2.3c.5-.4.5-1.1.1-1.4z"/></svg>',
    '⚙️': '<svg viewBox="0 0 24 24"><path d="M19.14 12.94c.04-.3.06-.61.06-.94 0-.32-.02-.64-.07-.94l2.03-1.58a.49.49 0 0 0 .12-.61l-1.92-3.32a.49.49 0 0 0-.59-.22l-2.39.96c-.5-.38-1.03-.7-1.62-.94l-.36-2.54a.48.48 0 0 0-.48-.41h-3.84c-.24 0-.43.17-.47.41l-.36 2.54c-.59.24-1.13.57-1.62.94l-2.39-.96a.49.49 0 0 0-.59.22L2.74 8.87c-.12.21-.08.47.12.61l2.03 1.58c-.05.3-.07.62-.07.94s.02.64.07.94l-2.03 1.58a.49.49 0 0 0-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54c.59-.24 1.13-.56 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32c.12-.22.07-.47-.12-.61l-2.01-1.58zM12 15.6c-1.98 0-3.6-1.62-3.6-3.6s1.62-3.6 3.6-3.6 3.6 1.62 3.6 3.6-1.62 3.6-3.6 3.6z"/></svg>',
    '⚡': '<svg viewBox="0 0 24 24"><path d="M7 2v11h3v9l7-10h-4l4-8z"/></svg>',
    '🎨': '<svg viewBox="0 0 24 24"><path d="M12 3a9 9 0 0 0 0 18h1.5v-2.25a2.25 2.25 0 0 1 4.5 0V21H21a0 0 0 0 0 0 0V12A9 9 0 0 0 12 3zM7.5 15a1.5 1.5 0 1 1 0-3 1.5 1.5 0 0 1 0 3zm3-4.5a1.5 1.5 0 1 1 0-3 1.5 1.5 0 0 1 0 3zm4.5 0a1.5 1.5 0 1 1 0-3 1.5 1.5 0 0 1 0 3z"/></svg>',
  };
  const iconSvg = (name) => svgMap[name] || '';

  const menuGroups = [
    { name: '数据管理', icon: '📊', items: [
      { key: 'vods', label: '视频管理', icon: '🎬' },
      { key: 'types', label: '分类管理', icon: '📂' },
      { key: 'actors', label: '演员管理', icon: '👤' },
    ]},
    { name: '资源采集', icon: '📥', items: [
      { key: 'collects', label: '采集管理', icon: '🔄' },
      { key: 'players', label: '播放器管理', icon: '▶️' },
    ]},
    { name: '系统管理', icon: '⚙️', items: [
      { key: 'database', label: '数据库', icon: '💾' },
      { key: 'themes', label: '模板管理', icon: '🎨' },
      { key: 'settings', label: '系统设置', icon: '🔧' },
    ]},
  ];
  const sidebarOpen = ref(false);

  // 首页(仪表盘)独立于分组菜单, 固定在侧边栏顶部
  const homeItem = { key: 'dashboard', label: '首页', icon: '📈' };

  // ---- Tab 页签管理 ----
  const openTabs = ref([{ key: 'dashboard', label: '首页', icon: '📈' }]);
  const activeTab = ref({ key: 'dashboard', label: '首页', icon: '📈' });
  const collapsedGroups = ref({});
  // menu 从 activeTab 派生，保持与原有 watch/menu 逻辑兼容
  const menu = computed(() => activeTab.value ? activeTab.value.key : 'dashboard');
  const currentMenuName = computed(() => activeTab.value ? activeTab.value.label : '');

  const openTab = (item) => {
    const existing = openTabs.value.find(t => t.key === item.key);
    if (existing) { activeTab.value = existing; sidebarOpen.value = false; return; }
    const tab = { key: item.key, label: item.label, icon: item.icon };
    openTabs.value.push(tab);
    activeTab.value = tab;
    sidebarOpen.value = false;
  };
  const closeTab = (tab) => {
    if (tab.key === 'dashboard') return;
    const idx = openTabs.value.findIndex(t => t.key === tab.key);
    if (idx < 0) return;
    openTabs.value.splice(idx, 1);
    if (activeTab.value.key === tab.key) {
      activeTab.value = openTabs.value[Math.min(idx, openTabs.value.length - 1)];
    }
  };
  const switchTab = (tab) => { activeTab.value = tab; };
  const toggleGroup = (gi) => { collapsedGroups.value[gi] = !collapsedGroups.value[gi]; };
  // 兼容旧的 switchMenu 调用
  const switchMenu = (key) => {
    const item = menuGroups.flatMap(g => g.items).find(i => i.key === key);
    if (item) openTab(item);
  };

  const http = async (path, options = {}) => {
    const headers = {};
    if (!(options.body instanceof FormData)) headers['Content-Type'] = 'application/json';
    if (token.value) headers['Authorization'] = 'Bearer ' + token.value;
    const r = await fetch('/api/admin' + path, { ...options, headers });
    const j = await r.json();
    if (j.code === 401) { logout(); }
    return j;
  };
  const elMsg = (msg, type = 'success') => ElementPlus.ElMessage({ message: msg, type });

  // ---- 登录 ----
  const loginForm = ref({ username: 'admin', password: '' });
  const loginLoading = ref(false);
  const loginError = ref('');
  // ---- 登录页外观配置(背景预设 + 主题色) ----
  const loginWrap = ref(null);
  const loginCfg = ref({ bg: 'dark', bg_img: '', c1: '#ff711f', c2: '#e50914' });
  const hexToRgba = (hex, a) => {
    const m = /^#?([0-9a-f]{6})$/i.exec((hex || '').trim());
    const n = m ? parseInt(m[1], 16) : 0xff711f;
    return 'rgba(' + ((n >> 16) & 255) + ',' + ((n >> 8) & 255) + ',' + (n & 255) + ',' + a + ')';
  };
  const applyLoginConfig = async () => {
    try {
      const r = await http('/login-config');
      if (r.code === 0 && r.data) loginCfg.value = { ...loginCfg.value, ...r.data };
    } catch (e) { /* 保持默认 */ }
    const el = loginWrap.value;
    if (!el) return;
    const c = loginCfg.value;
    el.style.setProperty('--login-c1', c.c1);
    el.style.setProperty('--login-c2', c.c2);
    el.style.setProperty('--login-c1-a14', hexToRgba(c.c1, .14));
    el.style.setProperty('--login-c2-a13', hexToRgba(c.c2, .13));
    el.style.setProperty('--login-c1-a16', hexToRgba(c.c1, .16));
    el.style.setProperty('--login-c2-a14', hexToRgba(c.c2, .14));
    el.style.setProperty('--login-c1-a18', hexToRgba(c.c1, .18));
    el.style.setProperty('--login-c1-a15', hexToRgba(c.c1, .15));
    el.style.setProperty('--login-c2-a35', hexToRgba(c.c2, .35));
    el.style.setProperty('--login-c2-a30', hexToRgba(c.c2, .30));
    el.style.setProperty('--login-c2-a42', hexToRgba(c.c2, .42));
    if (c.bg_img) el.style.setProperty('--login-bg-img', 'url(' + c.bg_img + ')');
  };
  onMounted(applyLoginConfig);
  const doLogin = async () => {
    loginError.value = '';
    if (!loginForm.value.username || !loginForm.value.password) { loginError.value = '请输入用户名和密码'; return; }
    loginLoading.value = true;
    try {
      const r = await http('/login', { method: 'POST', body: JSON.stringify(loginForm.value) });
      if (r.code === 0) {
        token.value = r.data.token;
        adminName.value = r.data.name;
        sessionStorage.setItem('iycms_token', r.data.token);
        sessionStorage.setItem('iycms_name', r.data.name);
        loadDashboard();
      } else { loginError.value = r.msg || '登录失败'; }
    } catch (e) { loginError.value = '网络错误, 无法连接服务器'; }
    loginLoading.value = false;
  };
  const logout = () => {
    token.value = ''; adminName.value = '';
    sessionStorage.removeItem('iycms_token'); sessionStorage.removeItem('iycms_name');
  };

  // ---- 仪表盘 ----
  const stats = ref({});
  const dashboardLoading = ref(false);
  const sysInfo = ref({
    cpu_percent: 0, cpu_model: '', cpu_cores: 0, load_avg: '',
    mem_used: 0, mem_total: 0, mem_percent: 0,
    disk_used: 0, disk_total: 0, disk_percent: 0,
    os_name: '', hostname: '', arch: '', system_uptime: '', process_uptime: '',
    start_time: '', go_version: '', goroutines: 0, heap_alloc: 0, sys_mem: 0, num_gc: 0,
    db_version: '', db_name: '', db_size: 0, db_tables: 0,
  });
  const loadDashboard = async () => {
    dashboardLoading.value = true;
    try {
      const [r, s] = await Promise.all([http('/dashboard'), http('/system/info')]);
      if (r.code === 0) stats.value = r.data || {};
      if (s.code === 0) sysInfo.value = s.data || {};
    } finally {
      dashboardLoading.value = false;
    }
  };
  // 百分比(用于进度条宽度, 防止除零)
  const pct = (used, total) => {
    if (!total || total <= 0) return 0;
    return Math.min(100, Math.round((used / total) * 100));
  };
  // 百分比展示: 保留一位小数
  const fmtPct = (v) => {
    const n = Number(v) || 0;
    return Math.round(n * 10) / 10;
  };
  // 顶部时钟(首页 hero 展示)
  const clock = ref('');
  const tickClock = () => {
    const d = new Date();
    const p = (n) => (n < 10 ? '0' + n : '' + n);
    const week = ['日', '一', '二', '三', '四', '五', '六'][d.getDay()];
    clock.value = d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) +
      ' 星期' + week + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  };
  tickClock();
  // 仪表盘在线刷新: 仅当前停留在首页且已登录时拉取
  setInterval(() => {
    tickClock();
    if (token.value && menu.value === 'dashboard') loadDashboard();
  }, 30000);

  // ---- 表格视图设置(全站共享) ----
  // 密度: small 紧凑 / default 标准 / large 宽松, 持久化到 localStorage
  const savedDensity = localStorage.getItem('iycms_table_density');
  const tableDensity = ref(['small', 'default', 'large'].includes(savedDensity) ? savedDensity : 'default');
  const setTableDensity = (v) => { tableDensity.value = v; localStorage.setItem('iycms_table_density', v); };
  // 顶部按钮展示当前密度文案
  const densityLabel = computed(() => ({ small: '紧凑', default: '标准', large: '宽松' }[tableDensity.value] || '标准'));
  // 自适应最大高度: 让长表格在内部滚动并固定表头, 小表格不受影响(max-height 仅在超出时生效)
  const calcTableMaxHeight = () => Math.max(300, window.innerHeight - 320);
  const tableMaxHeight = ref(calcTableMaxHeight());
  const syncTableHeight = () => { tableMaxHeight.value = calcTableMaxHeight(); };
  onMounted(() => window.addEventListener('resize', syncTableHeight));

  // ---- 工具函数 ----
  // 时间戳(秒)格式化为 YYYY-MM-DD HH:mm
  const formatTime = (sec) => {
    if (!sec) return '-';
    const d = new Date(Number(sec) * 1000);
    const p = (n) => (n < 10 ? '0' + n : '' + n);
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  };
  // 千分位格式化
  const formatNum = (n) => {
    if (n === null || n === undefined) return '0';
    return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  };
  // 字节格式化
  const formatBytes = (bytes) => {
    if (!bytes || bytes === 0) return '0 B';
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
  };
  // 图片预览
  const previewImage = (url) => {
    if (!url) { elMsg('暂无图片', 'warning'); return; }
    window.open(url, '_blank');
  };
  // 日志详情 JSON 解析(失败返回 null)
  const detailView = (detail) => {
    if (!detail) return null;
    try { return JSON.parse(detail); } catch (e) { return null; }
  };

  const api = {
    token, adminName, menu, menuGroups, homeItem, switchMenu, currentMenuName, iconSvg,
    sidebarOpen, openTabs, activeTab, collapsedGroups, openTab, closeTab, switchTab, toggleGroup,
    http, elMsg,
    loginForm, loginLoading, loginError, loginCfg, doLogin, logout,
    stats, sysInfo, loadDashboard, dashboardLoading, pct, fmtPct, clock,
    tableDensity, setTableDensity, densityLabel, tableMaxHeight,
    formatTime, formatNum, formatBytes, previewImage, detailView,
  };
  Object.assign(ctx, api);
  return api;
}
window.adminCore = adminCore;
