// 后台管理: 应用入口(组合各功能模块)
// 加载顺序: admin-core.js -> admin-data.js -> admin-collect.js -> admin-system.js -> admin-app.js
const picHolder = 'data:image/svg+xml;utf8,<svg xmlns="http://www.w3.org/2000/svg" width="60" height="80"><rect width="100%" height="100%" fill="%23eee"></el-dialog></svg>';

function adminSetup() {
  const ctx = {};
  // 按依赖顺序组合: core(基础能力) -> data/collect/system(业务模块)
  const core = adminCore(ctx);
  const data = adminData(ctx);
  const collect = adminCollect(ctx);
  const system = adminSystem(ctx);

  const { watch } = Vue;
  // 菜单切换时加载对应页面数据
  watch(core.menu, m => {
    if (m === 'dashboard') core.loadDashboard();
    if (m === 'vods') { data.loadTypes(); data.loadVods(); data.loadFilterOptions(); data.loadVodPlayers(); }
    if (m === 'types') data.loadTypes();
    if (m === 'actors') data.loadActors();
    if (m === 'collects') { collect.loadCollects(); collect.loadTasks(); collect.loadCollectLogs(); }
    if (m === 'players') system.loadPlayers();
    if (m === 'database') system.loadTables();
    if (m === 'themes') system.loadThemes();
    if (m === 'settings') system.loadSettings();
  });

  // 初始化: 已登录时预加载仪表盘与分类数据
  if (core.token.value) { core.loadDashboard(); data.loadTypes(); }

  return { ...core, ...data, ...collect, ...system, picHolder };
}

const { createApp } = Vue;
// 全局禁用表格列宽拖拽: 表头列不可随意移动(统一所有 el-table-column 默认 resizable=false)
try {
  if (typeof ElementPlus !== 'undefined' && ElementPlus.ElTableColumn && ElementPlus.ElTableColumn.props) {
    ElementPlus.ElTableColumn.props.resizable = { type: Boolean, default: false };
  }
} catch (e) {}
createApp({ setup: adminSetup }).use(ElementPlus).mount('#app');
