// 后台管理: 数据模块(视频管理/批量编辑/分类管理/演员管理)
// 模块工厂: 依赖 ctx 上的 http/elMsg(核心模块) 与 stats(仪表盘统计)
function adminData(ctx) {
  const { ref, computed } = Vue;
  const http = ctx.http;
  const elMsg = ctx.elMsg;
  const stats = ctx.stats;

  // ---- 视频 ----
  // 筛选下拉"未选"统一用 null(EP 对 null 显示 placeholder, 避免默认显示 0/-1 原始值)
  const vodQuery = ref({ type_id: null, keyword: '', status: null, sort: 'new', area: '', year: '', lang: '', has_play: null, page: 1, pagesize: 15 });
  const vods = ref([]); const vodTotal = ref(0); const vodLoading = ref(false);
  const vodSelection = ref([]); // 表格勾选的行
  const batchMoveDialog = ref(false); const batchMoveTypeID = ref(null);
  const allTypes = ref([]);
  // 筛选选项(地区/年份/语言, 从数据去重)
  const filterOptions = ref({ areas: [], years: [], langs: [] });
  const filterOptionsLoaded = ref(false);
  const loadFilterOptions = async () => {
    if (filterOptionsLoaded.value) return;
    const r = await http('/vods/filter-options');
    if (r.code === 0) {
      filterOptions.value = { areas: r.data.areas || [], years: r.data.years || [], langs: r.data.langs || [] };
      filterOptionsLoaded.value = true;
    }
  };
  const resetVodQuery = () => {
    vodQuery.value = { type_id: null, keyword: '', status: null, sort: 'new', area: '', year: '', lang: '', has_play: null, page: 1, pagesize: vodQuery.value.pagesize };
    loadVods();
  };
  const loadTypes = async () => {
    typeLoading.value = true;
    const r = await http('/types?mid=1');
    if (r.code === 0) allTypes.value = r.data || [];
    const r2 = await http('/types');
    if (r2.code === 0) {
      types.value = r2.data || [];
      // 直接在加载时计算顶级分类列表,避免 computed 对 proxy 数组的潜在问题
      parentTypes.value = types.value.filter(t => (t.level || 1) === 1);
    }
    typeLoading.value = false;
  };
  const loadVods = async () => {
    vodLoading.value = true;
    const q = new URLSearchParams();
    if (vodQuery.value.type_id) q.set('type_id', vodQuery.value.type_id);
    if (vodQuery.value.keyword) q.set('keyword', vodQuery.value.keyword);
    if (vodQuery.value.status) q.set('status', vodQuery.value.status);
    if (vodQuery.value.sort) q.set('sort', vodQuery.value.sort);
    if (vodQuery.value.area) q.set('area', vodQuery.value.area);
    if (vodQuery.value.year) q.set('year', vodQuery.value.year);
    if (vodQuery.value.lang) q.set('lang', vodQuery.value.lang);
    if (vodQuery.value.has_play) q.set('has_play', vodQuery.value.has_play);
    q.set('page', vodQuery.value.page); q.set('pagesize', vodQuery.value.pagesize);
    const r = await http('/vods?' + q.toString());
    vodLoading.value = false;
    if (r.code === 0) { vods.value = r.data.list || []; vodTotal.value = r.data.total || 0; }
  };
  // 按选中 ID 批量操作: delete/audit/unaudit/move
  const batchVodAction = async (action) => {
    const ids = vodSelection.value.map(v => v.vod_id);
    if (!ids.length) { elMsg('请先勾选视频', 'warning'); return; }
    if (action === 'delete') {
      try { await ElementPlus.ElMessageBox.confirm(`确认删除选中的 ${ids.length} 部视频? 删除后无法恢复`, '警告', { type: 'warning' }); }
      catch (e) { return; }
    }
    if (action === 'move') {
      if (!batchMoveTypeID.value) { elMsg('请选择目标分类', 'warning'); return; }
      try { await ElementPlus.ElMessageBox.confirm(`确认将 ${ids.length} 部视频移动到「${(allTypes.value.find(t => t.type_id === batchMoveTypeID.value) || {}).type_name || ''}」?`, '提示', { type: 'info' }); }
      catch (e) { return; }
    }
    const r = await http('/vods/batch', { method: 'POST', body: JSON.stringify({ ids, action, type_id: batchMoveTypeID.value }) });
    if (r.code === 0) {
      elMsg(r.msg || '操作成功');
      batchMoveDialog.value = false;
      loadVods();
    }
  };
  // 点击状态标签快速切换审核状态
  const toggleVodStatus = (row) => {
    const ids = [row.vod_id];
    const action = row.vod_status === 1 ? 'unaudit' : 'audit';
    http('/vods/batch', { method: 'POST', body: JSON.stringify({ ids, action }) }).then(r => {
      if (r.code === 0) { row.vod_status = row.vod_status === 1 ? 0 : 1; elMsg(r.msg || '已更新'); }
    });
  };
  const vodDialog = ref(false); const vodSaving = ref(false);
  const emptyVod = () => ({ vod_id: 0, type_id: null, vod_name: '', vod_sub: '', vod_remarks: '', vod_year: '', vod_area: '', vod_lang: '', vod_score: 0, vod_recommend: 0, vod_director: '', vod_actor: '', vod_pic: '', vod_pic_slide: '', vod_play_from: '', vod_play_url: '', vod_content: '', vod_status: 1 });
  const vodForm = ref(emptyVod());
  const openVodEdit = (row) => {
    vodForm.value = row ? { ...row } : emptyVod();
    if (!vodForm.value.type_id && allTypes.value.length) vodForm.value.type_id = allTypes.value[0].type_id;
    vodDialog.value = true;
  };
  const saveVod = async () => {
    if (!vodForm.value.vod_name) { elMsg('片名不能为空', 'warning'); return; }
    vodSaving.value = true;
    const r = await http('/vod', { method: 'POST', body: JSON.stringify(vodForm.value) });
    vodSaving.value = false;
    if (r.code === 0) { elMsg('保存成功'); vodDialog.value = false; loadVods(); }
    else elMsg(r.msg, 'error');
  };
  const deleteVod = async (row) => {
    await ElementPlus.ElMessageBox.confirm(`确认删除《${row.vod_name}》?`, '提示', { type: 'warning' });
    const r = await http('/vod/' + row.vod_id, { method: 'DELETE' });
    if (r.code === 0) { elMsg('删除成功'); loadVods(); }
    else elMsg(r.msg, 'error');
  };
  // 按分类批量删除
  const clearVodsByType = async () => {
    const typeID = vodQuery.value.type_id;
    if (!typeID) { elMsg('请先在分类筛选中选择要删除的分类', 'warning'); return; }
    const tname = typeMap.value[typeID] || ('#' + typeID);
    await ElementPlus.ElMessageBox.confirm(
      `确认删除分类「${tname}」及其子分类下的全部视频数据? 此操作不可恢复!`, '危险操作', { type: 'error', confirmButtonText: '确认删除' });
    const status = vodQuery.value.status;
    const q = new URLSearchParams({ type_id: typeID });
    if (status) q.set('status', status);
    const r = await http('/vods/by-type?' + q.toString(), { method: 'DELETE' });
    if (r.code === 0) { elMsg(r.msg); loadVods(); }
    else elMsg(r.msg, 'error');
  };
  // 清空全部数据
  const clearAllVods = async () => {
    await ElementPlus.ElMessageBox.confirm(
      '确认清空【全部】视频数据? 此操作将删除所有视频且不可恢复!', '危险操作', { type: 'error', confirmButtonText: '确认清空' });
    const r = await http('/vods/clear', { method: 'DELETE' });
    if (r.code === 0) { elMsg(r.msg); loadVods(); }
    else elMsg(r.msg, 'error');
  };
  // ---- 批量编辑视频 ----
  const batchUpdateDialog = ref(false); const batchUpdating = ref(false);
  const batchUpdateForm = ref({ filter_type_id: null, filter_status: null, update: { type_id: '', status: '', year: '', area: '', lang: '' } });
  const openBatchUpdate = () => {
    batchUpdateForm.value = { filter_type_id: null, filter_status: null, update: { type_id: '', status: '', year: '', area: '', lang: '' } };
    batchUpdateDialog.value = true;
  };
  const doBatchUpdate = async () => {
    const upd = batchUpdateForm.value.update || {};
    // 去掉空值
    const cleanUpdate = {};
    Object.keys(upd).forEach(k => { if (upd[k] !== '' && upd[k] !== null && upd[k] !== undefined) cleanUpdate[k] = upd[k]; });
    if (!Object.keys(cleanUpdate).length) { elMsg('请至少填写一个要修改的字段', 'warning'); return; }
    await ElementPlus.ElMessageBox.confirm('确认批量更新符合条件的视频?', '提示', { type: 'warning' });
    batchUpdating.value = true;
    const r = await http('/vods/batch-update', { method: 'POST', body: JSON.stringify({
      filter_type_id: batchUpdateForm.value.filter_type_id || 0,
      filter_status: batchUpdateForm.value.filter_status || 0,
      update: cleanUpdate,
    }) });
    batchUpdating.value = false;
    if (r.code === 0) { elMsg(r.msg); batchUpdateDialog.value = false; loadVods(); }
    else elMsg(r.msg, 'error');
  };
  // 图表百分比(取最大值归一化)
  const typeDistPercent = (count) => {
    const list = stats.value.type_dist || [];
    const max = Math.max(...list.map(d => d.count), 1);
    return Math.max(4, Math.round(count / max * 100));
  };
  const trendPercent = (count) => {
    const list = stats.value.trend || [];
    const max = Math.max(...list.map(d => d.count), 1);
    return Math.max(4, Math.round(count / max * 100));
  };

  // ---- 分类 ----
  const types = ref([]); const typeLoading = ref(false);
  // 顶级分类(供父分类下拉选择)——在 loadTypes 中直接计算赋值,避免 computed 对 proxy 数组的潜在问题
  const parentTypes = ref([]);
  // 树形分组数据:顶级分类在前,其子分类紧跟其后
  const typeTreeData = computed(() => {
    const arr = types.value || [];
    const result = [];
    const topList = arr.filter(t => (t.level || 1) === 1);
    for (const top of topList) {
      result.push(top);
      const children = arr.filter(t => t.type_pid === top.type_id);
      for (const c of children) result.push({ ...c, _isChild: true });
    }
    return result;
  });
  // 分类 ID -> 名称 映射, 供视频列表等展示分类名
  const typeMap = computed(() => {
    const m = {};
    (types.value || []).forEach(t => { m[t.type_id] = t.type_name; });
    return m;
  });
  const typeDialog = ref(false); const typeSaving = ref(false);
  const emptyType = () => ({ type_id: 0, type_name: '', type_en: '', type_pid: 0, type_sort: 0, type_status: 1, type_mid: 1 });
  const typeForm = ref(emptyType());
  const openTypeEdit = (row) => { typeForm.value = row ? { ...row } : emptyType(); typeDialog.value = true; };
  // 拼音自动生成
  const autoPinyin = async () => {
    const name = (typeForm.value.type_name || '').trim();
    if (!name) { elMsg('请先输入分类名称', 'warning'); return; }
    const r = await http('/types/pinyin?name=' + encodeURIComponent(name));
    if (r.code === 0 && r.data && r.data.pinyin) { typeForm.value.type_en = r.data.pinyin; }
    else elMsg(r.msg || '生成失败', 'error');
  };
  const saveType = async () => {
    if (!typeForm.value.type_name) { elMsg('分类名称不能为空', 'warning'); return; }
    typeSaving.value = true;
    const r = await http('/type', { method: 'POST', body: JSON.stringify(typeForm.value) });
    typeSaving.value = false;
    if (r.code === 0) { elMsg('保存成功'); typeDialog.value = false; loadTypes(); }
    else elMsg(r.msg, 'error');
  };
  const deleteType = async (row) => {
    const c = await ElementPlus.ElMessageBox.confirm(`确认删除分类「${row.type_name}」?`, '提示', { type: 'warning' });
    const r = await http('/type/' + row.type_id, { method: 'DELETE' });
    if (r.code === 0) { elMsg('删除成功'); loadTypes(); }
    else elMsg(r.msg, 'error');
  };
  // 海报上传（简化版：打开文件选择，实际项目中需对接后端上传接口）
  const uploadPoster = () => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'image/*';
    input.onchange = async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      // TODO: 实际项目中应调用后端上传接口
      // 这里仅做演示：使用 FileReader 转为 base64
      const reader = new FileReader();
      reader.onload = (ev) => {
        vodForm.value.vod_pic = ev.target.result;
        elMsg('海报已选择（演示模式，实际需上传至服务器）', 'success');
      };
      reader.readAsDataURL(file);
    };
    input.click();
  };
  // Hero大图上传
  const uploadSlidePic = () => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'image/*';
    input.onchange = async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      // TODO: 实际项目中应调用后端上传接口
      const reader = new FileReader();
      reader.onload = (ev) => {
        vodForm.value.vod_pic_slide = ev.target.result;
        elMsg('Hero大图已选择（演示模式，实际需上传至服务器）', 'success');
      };
      reader.readAsDataURL(file);
    };
    input.click();
  };

  // ---- 批量新增分类 ----
  const batchDialog = ref(false); const batchSaving = ref(false);
  const batchForm = ref({ type_pid: 0, names: '', type_sort: 0, type_status: 1 });
  const openBatchType = () => { batchForm.value = { type_pid: 0, names: '', type_sort: 0, type_status: 1 }; batchDialog.value = true; };
  const saveBatchTypes = async () => {
    const lines = (batchForm.value.names || '').split('\n').map(s => s.trim()).filter(s => s);
    if (!lines.length) { elMsg('请至少填写一个分类名称', 'warning'); return; }
    const items = lines.map(line => {
      // 支持 "名称,english" 指定英文标识
      const comma = line.indexOf(',');
      let name = line, en = '';
      if (comma > 0) { name = line.slice(0, comma).trim(); en = line.slice(comma + 1).trim(); }
      return { type_name: name, type_en: en, type_pid: batchForm.value.type_pid || 0, type_sort: batchForm.value.type_sort, type_status: batchForm.value.type_status, type_mid: 1 };
    });
    batchSaving.value = true;
    const r = await http('/types/batch', { method: 'POST', body: JSON.stringify(items) });
    batchSaving.value = false;
    if (r.code === 0) { elMsg(r.msg || '批量创建成功'); batchDialog.value = false; loadTypes(); }
    else elMsg(r.msg, 'error');
  };

  // ---- 从资源站获取分类 ----
  const importRemoteDialog = ref(false); const importRemoteLoading = ref(false);
  const importRemoteForm = ref({ collect_url: '', collect_type: 0 });
  const openImportRemote = () => { importRemoteForm.value = { collect_url: '', collect_type: 0 }; importRemoteDialog.value = true; };
  const doImportRemote = async () => {
    if (!importRemoteForm.value.collect_url) { elMsg('请填写资源站接口地址', 'warning'); return; }
    importRemoteLoading.value = true;
    const r = await http('/types/import-remote', { method: 'POST', body: JSON.stringify(importRemoteForm.value) });
    importRemoteLoading.value = false;
    if (r.code === 0) { elMsg(r.msg || '导入成功'); importRemoteDialog.value = false; loadTypes(); }
    else elMsg(r.msg, 'error');
  };

  // ---- 演员管理 ----
  const actors = ref([]);
  const actorTotal = ref(0);
  const actorLoading = ref(false);
  const actorQuery = ref({ keyword: '', type_id: '', sex: null, sort: 'time', page: 1, pagesize: 20 });
  const actorDialog = ref(false);
  const actorForm = ref({});
  const loadActors = async () => {
    actorLoading.value = true;
    const q = actorQuery.value;
    const params = new URLSearchParams({ page: q.page, pagesize: q.pagesize, sort: q.sort });
    if (q.keyword) params.set('keyword', q.keyword);
    if (q.type_id) params.set('type_id', q.type_id);
    if (q.sex >= 0) params.set('sex', q.sex);
    const r = await http('/actors?' + params.toString());
    actorLoading.value = false;
    if (r.code === 0) { actors.value = r.data.list; actorTotal.value = r.data.total; }
  };
  const openActorEdit = (row) => {
    actorForm.value = row ? { ...row } : { actor_name: '', actor_alias: '', actor_sex: 0, actor_area: '', actor_pic: '', actor_content: '' };
    actorDialog.value = true;
  };
  const saveActor = async () => {
    const r = await http('/actor', { method: 'POST', body: JSON.stringify(actorForm.value) });
    if (r.code === 0) { elMsg('保存成功'); actorDialog.value = false; loadActors(); }
    else elMsg(r.msg, 'error');
  };
  const deleteActor = async (row) => {
    await ElementPlus.ElMessageBox.confirm(`确认删除演员「${row.actor_name}」?`, '提示', { type: 'warning' });
    const r = await http('/actor/' + row.actor_id, { method: 'DELETE' });
    if (r.code === 0) { elMsg('删除成功'); loadActors(); }
    else elMsg(r.msg, 'error');
  };

  const api = {
    vodQuery, vods, vodTotal, vodLoading, vodSelection, batchMoveDialog, batchMoveTypeID, allTypes,
    filterOptions, filterOptionsLoaded, loadFilterOptions, resetVodQuery, loadTypes, loadVods,
    batchVodAction, toggleVodStatus,
    vodDialog, vodSaving, vodForm, openVodEdit, saveVod, deleteVod, clearVodsByType, clearAllVods,
    batchUpdateDialog, batchUpdating, batchUpdateForm, openBatchUpdate, doBatchUpdate, typeDistPercent, trendPercent,
    types, typeTreeData, typeLoading, parentTypes, typeMap,
    typeDialog, typeSaving, typeForm, openTypeEdit, autoPinyin, saveType, deleteType,
    uploadPoster, uploadSlidePic,
    batchDialog, batchSaving, batchForm, openBatchType, saveBatchTypes,
    importRemoteDialog, importRemoteLoading, importRemoteForm, openImportRemote, doImportRemote,
    actors, actorTotal, actorLoading, actorQuery, loadActors, actorDialog, actorForm, openActorEdit, saveActor, deleteActor,
  };
  Object.assign(ctx, api);
  return api;
}
window.adminData = adminData;
