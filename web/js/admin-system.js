// 后台管理: 系统模块(播放器管理/系统设置/模板管理/数据库管理)
// 模块工厂: 依赖 ctx 上的 http/elMsg(核心模块)
function adminSystem(ctx) {
  const { ref, computed } = Vue;
  const http = ctx.http;
  const elMsg = ctx.elMsg;

  // ---- 播放器 ----
  const players = ref([]); const playerLoading = ref(false);
  const loadPlayers = async () => {
    playerLoading.value = true;
    const r = await http('/players');
    playerLoading.value = false;
    if (r.code === 0) players.value = r.data || [];
  };
  const playerDialog = ref(false);
  const emptyPlayer = () => ({ player_id: 0, player_name: '', player_flag: '', player_type: 0, player_sort: 0, player_status: 1, player_code: '', player_parse: '', player_info: '' });
  const playerForm = ref(emptyPlayer());
  const openPlayerEdit = (row) => { playerForm.value = row ? { ...row } : emptyPlayer(); playerDialog.value = true; };
  const savePlayer = async () => {
    if (!playerForm.value.player_name || !playerForm.value.player_flag) { elMsg('播放器名称和flag标识不能为空', 'warning'); return; }
    const r = await http('/player', { method: 'POST', body: JSON.stringify(playerForm.value) });
    if (r.code === 0) { elMsg('保存成功'); playerDialog.value = false; loadPlayers(); }
    else elMsg(r.msg, 'error');
  };
  const deletePlayer = async (row) => {
    await ElementPlus.ElMessageBox.confirm(`确认删除播放器「${row.player_name}」?`, '提示', { type: 'warning' });
    const r = await http('/player/' + row.player_id, { method: 'DELETE' });
    if (r.code === 0) { elMsg('删除成功'); loadPlayers(); }
    else elMsg(r.msg, 'error');
  };

  // ---- 设置 ----
  const settings = ref({});
  const settingSaving = ref(false);
  const loadSettings = async () => {
    const r = await http('/settings');
    if (r.code === 0) {
      const d = r.data || {};
      // 播放器设置默认值(防止后端未初始化时字段缺失)
      d.player_jx_url = d.player_jx_url ?? 'https://jx.xmflv.com/?url=';
      d.player_jx_enable = d.player_jx_enable ?? '1';
      d.player_autonext = d.player_autonext ?? '1';
      d.player_preload = d.player_preload ?? 'auto';
      d.player_default = d.player_default ?? 'dplayer';
      // 登录页设置默认值
      d.login_bg = d.login_bg ?? 'dark';
      d.login_bg_img = d.login_bg_img ?? '';
      d.login_c1 = d.login_c1 ?? '#ff711f';
      d.login_c2 = d.login_c2 ?? '#e50914';
      settings.value = d;
    }
  };
  const saveSettings = async () => {
    settingSaving.value = true;
    const r = await http('/settings', { method: 'POST', body: JSON.stringify(settings.value) });
    settingSaving.value = false;
    if (r.code === 0) elMsg('保存成功'); else elMsg(r.msg, 'error');
  };

  // ---- 用户管理(修改密码) ----
  const pwdForm = ref({ old_password: '', new_password: '', confirm: '' });
  const pwdSaving = ref(false);
  const changePassword = async () => {
    if (!pwdForm.value.old_password || !pwdForm.value.new_password) { elMsg('请填写原密码和新密码', 'warning'); return; }
    if (pwdForm.value.new_password.length < 6) { elMsg('新密码长度至少 6 位', 'warning'); return; }
    if (pwdForm.value.new_password !== pwdForm.value.confirm) { elMsg('两次输入的新密码不一致', 'warning'); return; }
    pwdSaving.value = true;
    const r = await http('/password', { method: 'POST', body: JSON.stringify({ old_password: pwdForm.value.old_password, new_password: pwdForm.value.new_password }) });
    pwdSaving.value = false;
    if (r.code === 0) { elMsg('密码修改成功'); pwdForm.value = { old_password: '', new_password: '', confirm: '' }; }
    else elMsg(r.msg, 'error');
  };

  // ---- 模板管理 ----
  const themes = ref([]);
  const themeLoading = ref(false);
  const loadThemes = async () => {
    themeLoading.value = true;
    const r = await http('/themes');
    themeLoading.value = false;
    if (r.code === 0) { themes.value = r.data || []; loadThemeCfg(); }
    else elMsg(r.msg, 'error');
  };
  const switchTheme = async (row) => {
    try {
      await ElementPlus.ElMessageBox.confirm('切换主题后前台立即生效, 确认切换到「' + row.title + '」?', '切换主题', { type: 'warning' });
    } catch (e) { return; }
    const r = await http('/theme/switch', { method: 'POST', body: JSON.stringify({ name: row.name }) });
    if (r.code === 0) { elMsg('已切换到「' + row.title + '」'); loadThemes(); }
    else elMsg(r.msg, 'error');
  };

  // ---- 上传主题包 ----
  const themeUploadVisible = ref(false);
  const themeUploading = ref(false);
  const themeFile = ref(null);
  const themeFileList = ref([]);
  const themeUploadRef = ref(null);
  const onThemeFileChange = (file) => {
    themeFile.value = file.raw;
    themeFileList.value = [file];
  };
  const doThemeUpload = async () => {
    if (!themeFile.value) { elMsg('请选择 zip 文件', 'warning'); return; }
    themeUploading.value = true;
    const fd = new FormData();
    fd.append('file', themeFile.value);
    try {
      const r = await http('/theme/upload', { method: 'POST', body: fd });
      if (r.code === 0) {
        elMsg(r.msg || '主题安装成功');
        themeUploadVisible.value = false;
        themeFile.value = null;
        themeFileList.value = [];
        loadThemes();
      } else {
        elMsg(r.msg || '上传失败', 'error');
      }
    } catch (e) {
      elMsg('上传失败: ' + (e.message || e), 'error');
    }
    themeUploading.value = false;
  };

  // ---- 主题配置面板 ----
  const cfgTab = ref('site');
  const cfgSaving = ref(false);
  const themeCfg = ref({ site: {}, home: { slide: {}, hot: {}, types: {} } });
  const currentThemeName = computed(() => {
    const t = themes.value.find(t => t.current);
    return t ? t.title : '(未选择)';
  });
  const loadThemeCfg = async () => {
    const r = await http('/theme/config');
    if (r.code === 0 && r.data) {
      const cfg = r.data;
      // 热门推荐门槛限定 1-8(旧配置可能为 0/9, 归一到 1)
      if (cfg.home && cfg.home.hot && (!cfg.home.hot.recommend || cfg.home.hot.recommend > 8)) cfg.home.hot.recommend = 1;
      themeCfg.value = cfg;
    }
  };
  const saveThemeCfg = async () => {
    cfgSaving.value = true;
    const r = await http('/theme/config', { method: 'POST', body: JSON.stringify(themeCfg.value) });
    cfgSaving.value = false;
    if (r.code === 0) elMsg('已保存, 前台立即生效');
    else elMsg(r.msg, 'error');
  };
  // ---- 数据库管理 ----
  const dbTables = ref([]);
  const dbLoading = ref(false);
  const dbOptimizing = ref(false);
  const loadTables = async () => {
    dbLoading.value = true;
    const r = await http('/database/tables');
    dbLoading.value = false;
    if (r.code === 0) { dbTables.value = r.data || []; }
  };
  const optimizeTable = async (row) => {
    row._optimizing = true;
    const r = await http('/database/optimize', { method: 'POST', body: JSON.stringify({ table: row.name }) });
    row._optimizing = false;
    if (r.code === 0) { elMsg('优化完成'); loadTables(); }
    else elMsg(r.msg, 'error');
  };
  const optimizeAllTables = async () => {
    dbOptimizing.value = true;
    const r = await http('/database/optimize-all', { method: 'POST' });
    dbOptimizing.value = false;
    if (r.code === 0) { elMsg(r.msg); loadTables(); }
    else elMsg(r.msg, 'error');
  };

  const api = {
    players, playerLoading, playerDialog, playerForm, openPlayerEdit, savePlayer, deletePlayer, loadPlayers,
    settings, settingSaving, loadSettings, saveSettings,
    pwdForm, pwdSaving, changePassword,
    themes, themeLoading, loadThemes, switchTheme,
    themeUploadVisible, themeUploading, themeFile, themeFileList, themeUploadRef, onThemeFileChange, doThemeUpload,
    cfgTab, cfgSaving, themeCfg, currentThemeName, loadThemeCfg, saveThemeCfg,
    dbTables, dbLoading, dbOptimizing, loadTables, optimizeTable, optimizeAllTables,
  };
  Object.assign(ctx, api);
  return api;
}
window.adminSystem = adminSystem;
