// 后台管理: 采集模块(采集规则/任务轮询/分类绑定/采集日志)
// 模块工厂: 依赖 ctx 上的 http/elMsg(核心模块)、menu(轮询判断)、allTypes(智能绑定)
function adminCollect(ctx) {
  const { ref, computed } = Vue;
  const http = ctx.http;
  const elMsg = ctx.elMsg;
  const menu = ctx.menu;
  const allTypes = ctx.allTypes;

  // ---- 采集 ----
  const collects = ref([]); const collectLoading = ref(false);
  const tasks = ref([]); const taskTimer = ref(null);
  const loadCollects = async () => {
    collectLoading.value = true;
    const r = await http('/collects');
    collectLoading.value = false;
    if (r.code === 0) {
      collects.value = (r.data || []).map(rc => ({ ...rc, _running: false }));
      // 标记运行中的
      tasks.value.forEach(t => {
        if (t.status === 'running') {
          const rc = collects.value.find(c => c.collect_id === t.collect_id);
          if (rc) rc._running = true;
        }
      });
    }
  };
  const loadTasks = async () => {
    const r = await http('/tasks?limit=20');
    if (r.code === 0) {
      tasks.value = r.data || [];
      collects.value.forEach(rc => {
        rc._running = tasks.value.some(t => t.status === 'running' && t.collect_id === rc.collect_id);
      });
    }
  };
  const startTaskPolling = () => {
    clearInterval(taskTimer.value);
    taskTimer.value = setInterval(async () => {
      if (menu.value !== 'collects') return;
      await loadTasks();
      // 有任务运行中时同步刷新日志列表, 实时展示采集过程(每页一条过程日志)
      if (tasks.value.some(t => t.status === 'running')) {
        await loadCollectLogs();
        // 苹果CMS式实时面板自动滚动到底部, 始终展示最新影片处理记录
        Vue.nextTick(() => {
          const box = document.querySelector('.live-body');
          if (box) box.scrollTop = box.scrollHeight;
        });
      }
    }, 3000);
  };
  startTaskPolling();

  const collectDialog = ref(false);
  const scheduleMode = ref('off'); // 调度模式: off 不启用 / time 每天定时 / interval 间隔采集
  const emptyCollect = () => ({ collect_id: 0, collect_name: '', collect_url: '', collect_type: 1, collect_mid: 1, collect_param: '', collect_appid: '', collect_appkey: '', collect_opt: 0, collect_filter: 1, collect_filter_from: '', collect_filter_year: '', collect_filter_lang: '', collect_filter_area: '', collect_filter_actor: '', collect_timer: '', collect_interval: 0, collect_auto_range: 'today' });
  const collectForm = ref(emptyCollect());
  const rangeLabel = (r) => ({ today: '今日', week: '本周', all: '全部' })[r] || '今日';
  // 调度摘要(供表格列展示): { on, mode, label, range }
  const scheduleSummary = (row) => {
    if (row.collect_timer && String(row.collect_timer).trim()) {
      return { on: true, mode: 'time', label: String(row.collect_timer).trim(), range: rangeLabel(row.collect_auto_range) };
    }
    if (Number(row.collect_interval) > 0) {
      return { on: true, mode: 'interval', label: '每' + row.collect_interval + '小时', range: rangeLabel(row.collect_auto_range) };
    }
    return { on: false, mode: 'off', label: '', range: '' };
  };
  const openCollectEdit = (row) => {
    collectForm.value = row ? { ...row, collect_auto_range: row.collect_auto_range || 'today' } : emptyCollect();
    const f = collectForm.value;
    if (f.collect_timer && String(f.collect_timer).trim()) scheduleMode.value = 'time';
    else if (Number(f.collect_interval) > 0) scheduleMode.value = 'interval';
    else scheduleMode.value = 'off';
    collectDialog.value = true;
  };
  const saveCollect = async () => {
    if (!collectForm.value.collect_name || !collectForm.value.collect_url) { elMsg('名称和接口地址不能为空', 'warning'); return; }
    const f = collectForm.value;
    // 按调度模式归一化(后端保存层会再校验一次), 确保只提交当前模式对应的字段, 避免 timer/interval 同时存在
    if (scheduleMode.value === 'time') {
      f.collect_interval = 0;
      if (!f.collect_timer || !String(f.collect_timer).trim()) { elMsg('请填写定时时间', 'warning'); return; }
    } else if (scheduleMode.value === 'interval') {
      f.collect_timer = '';
      if (!Number(f.collect_interval) || Number(f.collect_interval) < 1) { elMsg('间隔小时数需大于 0', 'warning'); return; }
    } else {
      f.collect_timer = ''; f.collect_interval = 0;
    }
    const r = await http('/collect', { method: 'POST', body: JSON.stringify(f) });
    if (r.code === 0) { elMsg('保存成功'); collectDialog.value = false; loadCollects(); }
    else elMsg(r.msg, 'error');
  };
  const deleteCollect = async (row) => {
    await ElementPlus.ElMessageBox.confirm(`确认删除规则「${row.collect_name}」?`, '提示', { type: 'warning' });
    const r = await http('/collect/' + row.collect_id, { method: 'DELETE' });
    if (r.code === 0) { elMsg('删除成功'); loadCollects(); }
    else elMsg(r.msg, 'error');
  };

  // ---- 分类绑定(苹果CMS模式: 全局绑定表, 远程分类ID -> 本地分类ID) ----
  const bindDialog = ref(false);
  const bindRule = ref({ collect_id: 0, collect_name: '', collect_url: '' });
  const remoteTypes = ref([]);        // [{type_id, type_name}]
  const remoteTypesLoading = ref(false);
  const typeBind = ref({});           // key = 远程分类 type_id, value = 本地分类 type_id
  const bindAllType = ref(null);
  const boundCount = computed(() => remoteTypes.value.filter(rt => typeBind.value[rt.type_id]).length);
  // 判断本地分类ID是否仍然有效(存在于当前分类表中); 分类表重建后旧绑定会失效
  const typeValid = (id) => allTypes.value.some(t => t.type_id === Number(id));

  // 打开绑定弹窗: 先加载已有绑定
  const openBindDialog = async (row) => {
    bindRule.value = { collect_id: row.collect_id, collect_name: row.collect_name, collect_url: row.collect_url };
    remoteTypes.value = [];
    typeBind.value = {};
    bindAllType.value = null;
    bindDialog.value = true;
    // 加载该接口已有的全局绑定
    const r = await http('/collect/binds?collect_url=' + encodeURIComponent(row.collect_url));
    if (r.code === 0 && r.data && r.data.length) {
      const map = {};
      r.data.forEach(b => { if (b.local_type_id > 0) map[b.remote_type_id] = b.local_type_id; });
      typeBind.value = map;
    }
  };
  // 获取远程分类(带 type_id)
  const fetchRemoteTypes = async () => {
    if (!bindRule.value.collect_url) { elMsg('请先填写接口地址', 'warning'); return; }
    remoteTypesLoading.value = true;
    try {
      const body = { collect_url: bindRule.value.collect_url };
      const r = await http('/collect/types/preview', { method: 'POST', body: JSON.stringify(body) });
      if (r.code === 0) {
        remoteTypes.value = r.data || [];
        elMsg('获取到 ' + remoteTypes.value.length + ' 个远程分类');
      } else elMsg(r.msg, 'error');
    } finally { remoteTypesLoading.value = false; }
  };
  // 单个绑定: 选择本地分类后实时保存到后端
  const setBind = async (rt, val) => {
    const localID = val ? Number(val) : 0;
    typeBind.value[rt.type_id] = localID;
    const body = {
      collect_url: bindRule.value.collect_url,
      remote_type_id: Number(rt.type_id),
      remote_name: rt.type_name,
      local_type_id: localID,
    };
    const r = await http('/collect/bind', { method: 'POST', body: JSON.stringify(body) });
    if (r.code !== 0) { elMsg(r.msg, 'error'); typeBind.value[rt.type_id] = localID ? 0 : localID; }
  };
  // 全部绑定到指定本地分类
  const bindAllSame = async () => {
    if (!bindAllType.value) { elMsg('请先选择要绑定到的本地分类', 'warning'); return; }
    const tid = bindAllType.value;
    for (const rt of remoteTypes.value) {
      typeBind.value[rt.type_id] = tid;
      await http('/collect/bind', { method: 'POST', body: JSON.stringify({
        collect_url: bindRule.value.collect_url, remote_type_id: Number(rt.type_id), remote_name: rt.type_name, local_type_id: Number(tid),
      }) });
    }
    elMsg('已全部绑定');
  };
  // 全部设为不采集
  const clearAllBind = async () => {
    for (const rt of remoteTypes.value) {
      typeBind.value[rt.type_id] = 0;
      await http('/collect/bind', { method: 'POST', body: JSON.stringify({
        collect_url: bindRule.value.collect_url, remote_type_id: Number(rt.type_id), remote_name: rt.type_name, local_type_id: 0,
      }) });
    }
    elMsg('已全部设为不采集');
  };
  // 智能绑定: 按远程分类名自动匹配同名本地分类, 匹配不上的跳过(留给手动)
  const smartBind = async () => {
    if (!remoteTypes.value.length) { elMsg('请先获取远程分类', 'warning'); return; }
    if (!allTypes.value.length) { elMsg('本地分类为空', 'warning'); return; }
    // 构建本地分类名 -> type_id 映射(忽略空白/大小写)
    const localMap = {};
    allTypes.value.forEach(t => {
      if (t.type_name) localMap[String(t.type_name).trim().toLowerCase()] = t.type_id;
    });
    let matched = 0, skipped = 0;
    for (const rt of remoteTypes.value) {
      const key = String(rt.type_name || '').trim().toLowerCase();
      if (localMap[key] !== undefined) {
        // 同名匹配成功, 自动绑定
        typeBind.value[rt.type_id] = localMap[key];
        await http('/collect/bind', { method: 'POST', body: JSON.stringify({
          collect_url: bindRule.value.collect_url, remote_type_id: Number(rt.type_id), remote_name: rt.type_name, local_type_id: Number(localMap[key]),
        }) });
        matched++;
      } else {
        skipped++;
      }
    }
    if (matched) {
      elMsg(`智能绑定完成: 匹配 ${matched} 个, 未匹配 ${skipped} 个(请手动绑定)`);
    } else {
      elMsg(`未找到同名本地分类, 请手动绑定`, 'warning');
    }
  };

  const startCollect = async (row, mode) => {
    // 苹果CMS模式: 检查该接口是否已绑定分类(全局绑定表)
    const r0 = await http('/collect/binds?collect_url=' + encodeURIComponent(row.collect_url));
    const bound = (r0.code === 0 && r0.data || []).filter(b => b.local_type_id > 0);
    if (!bound.length) {
      elMsg('该资源站尚未绑定分类, 请先点击「绑定分类」为远程分类选择本地分类', 'warning');
      return;
    }
    const r = await http('/collect/' + row.collect_id + '/start?mode=' + (mode || 'all'), { method: 'POST' });
    if (r.code === 0) { elMsg('采集任务已启动: #' + r.data.id); loadTasks(); }
    else elMsg(r.msg, 'error');
  };
  const stopCollect = async (taskId) => {
    const r = await http('/collect/' + taskId + '/stop', { method: 'POST' });
    if (r.code === 0) {
      elMsg('已发送停止指令');
      await loadTasks();
      // 任务停止后轮询不再刷新日志, 手动刷新以展示"已停止"状态日志
      loadCollectLogs();
    }
    else elMsg(r.msg, 'error');
  };
  // 运行中的任务(实时面板/停止按钮用, 任务状态统一在日志中体现)
  const runningTask = computed(() => tasks.value.find(t => t.status === 'running') || null);
  // 中断(已停止/失败)的任务, 可继续采集
  const resumableTasks = computed(() => tasks.value.filter(t => t.status === 'stopped' || t.status === 'failed'));
  // 停止全部运行中的任务
  const stopAllCollect = async () => {
    const ids = tasks.value.filter(t => t.status === 'running').map(t => t.id);
    for (const id of ids) await stopCollect(id);
  };
  // 清空已结束的采集任务记录
  const clearTasks = async () => {
    await ElementPlus.ElMessageBox.confirm('确认清空所有已结束的采集任务记录? 运行中的任务不受影响。', '提示', { type: 'warning' });
    const r = await http('/tasks/clear', { method: 'POST' });
    if (r.code === 0) { elMsg(r.msg || '已清理'); loadTasks(); loadCollects(); }
    else elMsg(r.msg, 'error');
  };
  // 从中断处继续采集
  const resumeTask = async (taskId) => {
    const r = await http('/task/' + taskId + '/resume', { method: 'POST' });
    if (r.code === 0) { elMsg(r.msg || '已继续采集'); loadTasks(); }
    else elMsg(r.msg, 'error');
  };
  const modeText = (h) => ({ 24: '今日', 168: '本周' })[h] || '全部';
  const viewTask = (id) => { loadTasks(); };
  const statusText = (s) => ({ running: '采集中', finished: '已完成', stopped: '已停止', failed: '失败' })[s] || s;
  const statusTag = (s) => ({ running: 'warning', finished: 'success', stopped: 'info', failed: 'danger' })[s] || 'info';
  const taskProgress = (t) => {
    const total = t.total_pages || t.total_count ? (t.total_pages || 1) : 1;
    return Math.min(100, Math.round((t.current_page / total) * 100));
  };

  // ---- 采集日志 ----
  const collectLogs = ref([]);
  const logTotal = ref(0);
  const logLoading = ref(false);
  const logQuery = ref({ collect_id: '', status: '', action: '', page: 1, pagesize: 30 });
  const logDetailRow = ref(null);   // 当前查看详情的日志行
  const logDetailVisible = ref(false);
  const openLogDetail = (row) => { logDetailRow.value = row; logDetailVisible.value = true; };
  const loadCollectLogs = async () => {
    logLoading.value = true;
    const q = logQuery.value;
    const params = new URLSearchParams({ page: q.page, pagesize: q.pagesize });
    if (q.collect_id) params.set('collect_id', q.collect_id);
    if (q.status) params.set('status', q.status);
    if (q.action) params.set('action', q.action);
    const r = await http('/collect-logs?' + params.toString());
    logLoading.value = false;
    if (r.code === 0) { collectLogs.value = r.data.list; logTotal.value = r.data.total; }
  };
  // 苹果CMS式实时日志: 提取某规则运行中的过程日志, 摊平逐条影片处理记录(按时间正序, 最近100条)
  const liveVodsFor = (ruleName) => {
    const out = [];
    for (let i = collectLogs.value.length - 1; i >= 0; i--) {
      const l = collectLogs.value[i];
      if (l.status !== 'running' || l.rule_name !== ruleName || !l.detail) continue;
      let d = null;
      try { d = JSON.parse(l.detail); } catch (e) { continue; }
      if (!d || !Array.isArray(d.vods)) continue;
      for (const v of d.vods) out.push(v);
    }
    return out.slice(-100);
  };
  // 实时统计: 从逐条明细汇总新增/更新/跳过
  const liveVodStats = (ruleName) => {
    const items = liveVodsFor(ruleName);
    return {
      added: items.filter(v => v.status === 'added').length,
      updated: items.filter(v => v.status === 'updated').length,
      skipped: items.filter(v => v.status === 'skipped').length,
    };
  };
  const clearCollectLogs = async () => {
    // 先停止运行中的任务, 否则清空后采集继续产生新日志, 看起来像没清空
    const running = tasks.value.filter(t => t.status === 'running');
    if (running.length) {
      for (const t of running) {
        try { await http('/collect/' + t.id + '/stop', { method: 'POST' }); } catch (e) { /* 忽略 */ }
      }
      // 等待任务真正停止(最多10秒), 让停止汇总日志先落库, 随后一并清空
      for (let i = 0; i < 10; i++) {
        await loadTasks();
        if (!tasks.value.some(t => t.status === 'running')) break;
        await new Promise(res => setTimeout(res, 1000));
      }
      // 后端先更新任务状态再写停止汇总日志, 中间有毫秒级间隙, 多等一会让日志落库
      await new Promise(res => setTimeout(res, 1500));
    }
    const r = await http('/collect-logs/clear', { method: 'POST', body: JSON.stringify({ keep_days: 0 }) });
    if (r.code === 0) {
      elMsg(r.msg || '已清空');
      loadCollectLogs();
      // 兑底: 若仍有迟到的日志落下且已无任务运行, 静默补清一次
      setTimeout(async () => {
        await loadCollectLogs();
        if (collectLogs.value.length && !tasks.value.some(t => t.status === 'running')) {
          const r2 = await http('/collect-logs/clear', { method: 'POST', body: JSON.stringify({ keep_days: 0 }) });
          if (r2.code === 0) loadCollectLogs();
        }
      }, 2500);
    }
    else elMsg(r.msg, 'error');
  };

  const api = {
    collects, collectLoading, loadCollects, collectDialog, collectForm, scheduleMode, scheduleSummary, rangeLabel, openCollectEdit, saveCollect, deleteCollect,
    bindDialog, bindRule, openBindDialog, fetchRemoteTypes, setBind,
    remoteTypes, remoteTypesLoading, typeBind, bindAllType, bindAllSame, clearAllBind, smartBind, boundCount, typeValid,
    startCollect, stopCollect, clearTasks, resumeTask, tasks, loadTasks, viewTask, statusText, statusTag, taskProgress, modeText,
    runningTask, resumableTasks, stopAllCollect,
    collectLogs, logTotal, logLoading, logQuery, loadCollectLogs, clearCollectLogs,
    logDetailRow, logDetailVisible, openLogDetail,
    liveVodsFor, liveVodStats,
  };
  Object.assign(ctx, api);
  return api;
}
window.adminCollect = adminCollect;
