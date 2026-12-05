// 后台管理: 数据模块(视频管理/批量编辑/分类管理/演员管理)
// 模块工厂: 依赖 ctx 上的 http/elMsg(核心模块) 与 stats(仪表盘统计)
function adminData(ctx) {
  const { ref, computed } = Vue;
  const http = ctx.http;
  const elMsg = ctx.elMsg;
  const stats = ctx.stats;

  // ---- 视频 ----
  // 筛选下拉"未选"统一用 null; 推荐度 0 是有效值, 需与 null 区分。
  const emptyVodQuery = () => ({
    type_id: null, keyword: '', status: null, recommend: null, isend: null,
    sort: 'new', area: '', year: '', lang: '', player: '', has_play: null, pic: null,
    page: 1, pagesize: 15,
  });
  const vodQuery = ref(emptyVodQuery());
  const vods = ref([]); const vodTotal = ref(0); const vodLoading = ref(false);
  const vodSelection = ref([]); const vodTableRef = ref(null);
  const vodAdvanced = ref(false);
  const batchMoveDialog = ref(false); const batchMoveTypeID = ref(null);
  const batchRecommendDialog = ref(false); const batchRecommendValue = ref(1);
  const allTypes = ref([]);
  const vodPlayers = ref([]); const vodPlayersLoaded = ref(false);
  const vodPlayerMap = computed(() => {
    const m = {};
    vodPlayers.value.forEach(p => { m[p.player_flag] = p; });
    return m;
  });
  const loadVodPlayers = async () => {
    if (vodPlayersLoaded.value) return;
    const r = await http('/players');
    if (r.code === 0) { vodPlayers.value = r.data || []; vodPlayersLoaded.value = true; }
  };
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
    const pagesize = vodQuery.value.pagesize;
    vodQuery.value = emptyVodQuery();
    vodQuery.value.pagesize = pagesize;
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
    const query = vodQuery.value;
    ['type_id', 'keyword', 'sort', 'area', 'year', 'lang', 'player'].forEach(k => {
      if (query[k]) q.set(k, query[k]);
    });
    ['status', 'recommend', 'isend', 'has_play', 'pic'].forEach(k => {
      if (query[k] !== null && query[k] !== '' && query[k] !== undefined) q.set(k, query[k]);
    });
    q.set('page', query.page); q.set('pagesize', query.pagesize);
    try {
      const r = await http('/vods?' + q.toString());
      if (r.code === 0) { vods.value = r.data.list || []; vodTotal.value = r.data.total || 0; }
      else elMsg(r.msg || '加载视频失败', 'error');
    } finally { vodLoading.value = false; }
  };
  // 按选中 ID 批量操作: delete/audit/unaudit/move/recommend/finish/unfinished
  const submitBatchVodAction = async (action, extra = {}) => {
    const ids = vodSelection.value.map(v => v.vod_id);
    if (!ids.length) { elMsg('请先勾选视频', 'warning'); return false; }
    const r = await http('/vods/batch', {
      method: 'POST',
      body: JSON.stringify({ ids, action, type_id: batchMoveTypeID.value, ...extra }),
    });
    if (r.code !== 0) { elMsg(r.msg || '操作失败', 'error'); return false; }
    elMsg(r.msg || '操作成功');
    batchMoveDialog.value = false; batchRecommendDialog.value = false;
    if (vodTableRef.value) vodTableRef.value.clearSelection();
    loadVods();
    return true;
  };
  const batchVodAction = async (action) => {
    const ids = vodSelection.value.map(v => v.vod_id);
    if (!ids.length) { elMsg('请先勾选视频', 'warning'); return; }
    if (action === 'recommend') { batchRecommendDialog.value = true; return; }
    if (action === 'delete') {
      try { await ElementPlus.ElMessageBox.confirm(`确认删除选中的 ${ids.length} 部视频? 删除后无法恢复`, '警告', { type: 'warning' }); }
      catch (e) { return; }
    }
    if (action === 'move') {
      if (!batchMoveTypeID.value) { elMsg('请选择目标分类', 'warning'); return; }
      try { await ElementPlus.ElMessageBox.confirm(`确认将 ${ids.length} 部视频移动到「${(allTypes.value.find(t => t.type_id === batchMoveTypeID.value) || {}).type_name || ''}」?`, '提示', { type: 'info' }); }
      catch (e) { return; }
    }
    await submitBatchVodAction(action);
  };
  const doBatchRecommend = () => submitBatchVodAction('recommend', { value: Number(batchRecommendValue.value) });
  // 表格推荐度: 点击数值选择后立即保存, 无需进入编辑抽屉。
  const updateVodRecommend = async (row, value) => {
    const recommend = Number(value);
    if (recommend === row.vod_recommend) return;
    const r = await http('/vods/batch', {
      method: 'POST', body: JSON.stringify({ ids: [row.vod_id], action: 'recommend', value: recommend }),
    });
    if (r.code === 0) { row.vod_recommend = recommend; elMsg(`《${row.vod_name}》推荐度已改为 ${recommend}`); }
    else elMsg(r.msg || '推荐度修改失败', 'error');
  };
  // 点击状态标签快速切换审核状态
  const toggleVodStatus = (row) => {
    const ids = [row.vod_id];
    const action = row.vod_status === 1 ? 'unaudit' : 'audit';
    http('/vods/batch', { method: 'POST', body: JSON.stringify({ ids, action }) }).then(r => {
      if (r.code === 0) { row.vod_status = row.vod_status === 1 ? 0 : 1; elMsg(r.msg || '已更新'); }
    });
  };

  // ---- 视频编辑: 完整详情 + 可视化播放线路 ----
  const vodDialog = ref(false); const vodSaving = ref(false); const vodDetailLoading = ref(false);
  const vodEditorTab = ref('base');
  const emptyVod = () => ({
    vod_id: 0, type_id: null, type_id_1: 0, group_id: 0,
    vod_name: '', vod_sub: '', vod_en: '', vod_status: 1, vod_letter: '', vod_color: '', vod_tag: '', vod_class: '',
    vod_pic: '', vod_pic_thumb: '', vod_pic_slide: '', vod_actor: '', vod_director: '', vod_writer: '', vod_blurb: '',
    vod_remarks: '', vod_area: '', vod_lang: '', vod_year: '', vod_version: '', vod_state: '',
    vod_total: 0, vod_serial: 0, vod_isend: 0, vod_points: 0,
    vod_hits: 0, vod_hits_day: 0, vod_hits_week: 0, vod_hits_month: 0, vod_up: 0, vod_down: 0,
    vod_score: 0, vod_score_all: 0, vod_score_num: 0, vod_recommend: 0, vod_douban_id: '', vod_content: '',
    vod_play_from: '', vod_play_server: '', vod_play_note: '', vod_play_url: '', vod_down_from: '', vod_down_url: '',
    vod_time: 0, vod_time_add: 0,
  });
  const vodForm = ref(emptyVod());
  const vodPlayGroups = ref([]);
  let vodPlayGroupKey = 0;
  // 按最大分组数解析, 历史脏数据也不会在打开编辑时被静默截断。
  const parseVodPlayGroups = (v) => {
    const parts = text => text ? String(text).split('$$$') : [];
    const froms = parts(v.vod_play_from), urls = parts(v.vod_play_url);
    const servers = parts(v.vod_play_server), notes = parts(v.vod_play_note);
    const size = Math.max(froms.length, urls.length, servers.length, notes.length);
    const groups = [];
    for (let i = 0; i < size; i++) {
      groups.push({
        key: ++vodPlayGroupKey, from: froms[i] || '', server: servers[i] || '', note: notes[i] || '',
        text: (urls[i] || '').replace(/#/g, '\n'),
      });
    }
    return groups;
  };
  const vodEpisodeCount = text => String(text || '').split(/\r?\n/).map(s => s.trim()).filter(Boolean).length;
  const vodPlaySummary = row => parseVodPlayGroups(row).filter(g => g.from && g.from !== 'no').map(g => {
    const p = vodPlayerMap.value[g.from];
    return { from: g.from, name: p ? p.player_name : g.from, status: p ? p.player_status : 0, count: vodEpisodeCount(g.text) };
  });
  const openVodEdit = async (row) => {
    vodEditorTab.value = 'base'; vodDialog.value = true; vodDetailLoading.value = !!row;
    await loadVodPlayers();
    if (row) {
      const r = await http('/vod/' + row.vod_id);
      vodDetailLoading.value = false;
      if (r.code !== 0) { elMsg(r.msg || '读取视频详情失败', 'error'); vodDialog.value = false; return; }
      vodForm.value = { ...emptyVod(), ...(r.data || {}) };
    } else {
      vodForm.value = emptyVod(); vodDetailLoading.value = false;
    }
    if (!vodForm.value.type_id && allTypes.value.length) vodForm.value.type_id = allTypes.value[0].type_id;
    vodPlayGroups.value = parseVodPlayGroups(vodForm.value);
  };
  const addVodPlayGroup = async () => {
    await loadVodPlayers();
    const used = vodPlayGroups.value.map(g => g.from);
    const p = vodPlayers.value.find(p => p.player_status === 1 && !used.includes(p.player_flag));
    vodPlayGroups.value.push({ key: ++vodPlayGroupKey, from: p ? p.player_flag : '', server: '', note: '', text: '' });
  };
  const removeVodPlayGroup = index => vodPlayGroups.value.splice(index, 1);
  const moveVodPlayGroup = (index, offset) => {
    const target = index + offset;
    if (target < 0 || target >= vodPlayGroups.value.length) return;
    const [group] = vodPlayGroups.value.splice(index, 1);
    vodPlayGroups.value.splice(target, 0, group);
  };
  const correctVodEpisodes = group => {
    const lines = String(group.text || '').split(/\r?\n/).map(s => s.trim()).filter(Boolean);
    group.text = lines.map((line, i) => line.includes('$') ? line : `${lines.length === 1 ? '正片' : '第' + (i + 1) + '集'}$${line}`).join('\n');
  };
  const reverseVodEpisodes = group => {
    group.text = String(group.text || '').split(/\r?\n/).map(s => s.trim()).filter(Boolean).reverse().join('\n');
  };
  const saveVod = async () => {
    if (!vodForm.value.vod_name) { elMsg('片名不能为空', 'warning'); vodEditorTab.value = 'base'; return; }
    if (!vodForm.value.type_id) { elMsg('请选择分类', 'warning'); vodEditorTab.value = 'base'; return; }
    const groups = vodPlayGroups.value.filter(g => g.from || g.text.trim() || g.server || g.note);
    const flags = []; const urls = [];
    for (const g of groups) {
      if (!g.from) { elMsg('每条播放线路都必须选择播放器', 'warning'); vodEditorTab.value = 'play'; return; }
      if (flags.includes(g.from)) { elMsg('播放线路不能重复: ' + g.from, 'warning'); vodEditorTab.value = 'play'; return; }
      flags.push(g.from);
      urls.push(String(g.text || '').split(/\r?\n/).map(s => s.trim()).filter(Boolean).join('#'));
    }
    vodForm.value.vod_play_from = groups.map(g => g.from).join('$$$');
    vodForm.value.vod_play_server = groups.map(g => g.server || '').join('$$$');
    vodForm.value.vod_play_note = groups.map(g => g.note || '').join('$$$');
    vodForm.value.vod_play_url = urls.join('$$$');
    vodSaving.value = true;
    const r = await http('/vod', { method: 'POST', body: JSON.stringify(vodForm.value) });
    vodSaving.value = false;
    if (r.code === 0) { elMsg('保存成功'); vodDialog.value = false; loadVods(); }
    else elMsg(r.msg, 'error');
  };
  const previewVod = row => window.open('/vod/' + row.vod_id + '.html', '_blank', 'noopener');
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
  const batchUpdateForm = ref({ filter_type_id: null, filter_status: null, update: { type_id: '', status: '', recommend: '', isend: '', year: '', area: '', lang: '' } });
  const openBatchUpdate = () => {
    batchUpdateForm.value = { filter_type_id: vodQuery.value.type_id, filter_status: vodQuery.value.status, update: { type_id: '', status: '', recommend: '', isend: '', year: '', area: '', lang: '' } };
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
  // 视频图片真实上传: 由后端校验格式/大小并保存到 uploads/vod/。
  const vodUploading = ref('');
  const uploadVodImage = (field) => {
    const input = document.createElement('input');
    input.type = 'file'; input.accept = 'image/jpeg,image/png,image/gif,image/webp';
    input.onchange = async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      if (file.size > 10 * 1024 * 1024) { elMsg('图片不能超过 10MB', 'warning'); return; }
      const fd = new FormData(); fd.append('file', file);
      vodUploading.value = field;
      try {
        const r = await http('/vod-image', { method: 'POST', body: fd });
        if (r.code === 0 && r.data && r.data.url) { vodForm.value[field] = r.data.url; elMsg('图片上传成功'); }
        else elMsg(r.msg || '图片上传失败', 'error');
      } finally { vodUploading.value = ''; }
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
    vodQuery, vods, vodTotal, vodLoading, vodSelection, vodTableRef, vodAdvanced,
    batchMoveDialog, batchMoveTypeID, batchRecommendDialog, batchRecommendValue,
    allTypes, vodPlayers, vodPlayerMap, loadVodPlayers,
    filterOptions, filterOptionsLoaded, loadFilterOptions, resetVodQuery, loadTypes, loadVods,
    batchVodAction, doBatchRecommend, updateVodRecommend, toggleVodStatus,
    vodDialog, vodSaving, vodDetailLoading, vodEditorTab, vodForm, vodPlayGroups,
    openVodEdit, saveVod, deleteVod, previewVod, clearVodsByType, clearAllVods,
    addVodPlayGroup, removeVodPlayGroup, moveVodPlayGroup, correctVodEpisodes, reverseVodEpisodes,
    vodEpisodeCount, vodPlaySummary, vodUploading, uploadVodImage,
    batchUpdateDialog, batchUpdating, batchUpdateForm, openBatchUpdate, doBatchUpdate,
    types, typeTreeData, typeLoading, parentTypes, typeMap,
    typeDialog, typeSaving, typeForm, openTypeEdit, autoPinyin, saveType, deleteType,
    batchDialog, batchSaving, batchForm, openBatchType, saveBatchTypes,
    importRemoteDialog, importRemoteLoading, importRemoteForm, openImportRemote, doImportRemote,
    actors, actorTotal, actorLoading, actorQuery, loadActors, actorDialog, actorForm, openActorEdit, saveActor, deleteActor,
  };
  Object.assign(ctx, api);
  return api;
}
window.adminData = adminData;
