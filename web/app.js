(function () {
  const $ = (id) => document.getElementById(id);
  const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const fmt = (n) => Number(n).toLocaleString('zh-CN');

  let presets = [];
  let activeId = null;

  function optionsFromUI() {
    return {
      smart_locate: $('optSmart').checked,
      compact_dom: $('optCompact').checked,
      incremental: $('optIncremental').checked,
      auto_retry: $('optRetry').checked,
    };
  }

  async function loadPresets() {
    try {
      const r = await fetch('/api/presets');
      presets = await r.json();
      const box = $('presetButtons');
      box.innerHTML = '';
      presets.forEach((p) => {
        const b = document.createElement('button');
        b.className = 'preset';
        b.textContent = p.name;
        b.onclick = () => selectPreset(p.id);
        b.dataset.id = p.id;
        box.appendChild(b);
      });
      if (presets.length) selectPreset(presets[0].id);
    } catch (e) {
      $('status').textContent = '无法加载预设：' + e.message;
    }
  }

  function selectPreset(id) {
    activeId = id;
    document.querySelectorAll('.preset').forEach((b) => b.classList.toggle('active', b.dataset.id === id));
    const p = presets.find((x) => x.id === id);
    if (!p) return;
    $('taskEditor').value = JSON.stringify(p.task, null, 2);
  }

  async function run() {
    let task;
    try {
      task = JSON.parse($('taskEditor').value);
    } catch (e) {
      alert('任务 JSON 格式错误：' + e.message);
      return;
    }
    task.options = optionsFromUI();
    $('runBtn').disabled = true;
    $('status').textContent = '执行中…';

    try {
      const r = await fetch('/api/compare', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(task),
      });
      if (!r.ok) throw new Error('HTTP ' + r.status);
      const data = await r.json();
      render(data);
      $('status').textContent = '完成';
    } catch (e) {
      $('status').textContent = '失败：' + e.message;
      alert('运行失败：' + e.message);
    } finally {
      $('runBtn').disabled = false;
    }
  }

  function render(d) {
    const m = d.engine.result.metrics;
    // KPI
    $('kRoundsOld').textContent = d.traditional.rounds;
    $('kRoundsNew').textContent = d.engine.rounds;
    $('kRoundsSub').textContent = 'AI ↔ 浏览器往返 · 减少 ' + Math.round(d.improvement.round_reduction) + '%';
    $('kTokensOld').textContent = fmt(d.traditional.tokens);
    $('kTokensNew').textContent = fmt(d.engine.tokens);
    $('kTokensSub').textContent = '节省 ' + Math.round(d.improvement.token_saving_pct) + '%';
    $('kMsOld').textContent = fmt(d.traditional.est_ms) + 'ms';
    $('kMsNew').textContent = fmt(d.engine.elapsed) + 'ms';
    $('kMsSub').textContent = '约 ' + (d.improvement.speedup_x || 0).toFixed(1) + 'x 加速（传统为估算）';
    $('kNodesOld').textContent = fmt(m.raw_nodes);
    $('kNodesNew').textContent = fmt(m.compact_nodes);
    $('kNodesSub').textContent = 'DOM 精简后需解析的元素';
    $('headline').textContent = d.improvement.headline +
      (m.incremental_skipped > 0 ? ' · 增量更新跳过 ' + m.incremental_skipped + ' 次重复返回' : '');

    // 传统 transcript
    const tr = $('transcript');
    if (!d.traditional.transcript.length) {
      tr.innerHTML = '<div class="empty">无步骤</div>';
    } else {
      tr.innerHTML = d.traditional.transcript.map((t) => `
        <div class="t-entry">
          <div class="t-top">
            <span class="t-round">第 ${t.round} 轮</span>
            <span class="t-act">${esc(t.action)}</span>
            <span class="t-stat">${fmt(t.dom_tokens)} token · ${fmt(t.dom_nodes)} 节点</span>
          </div>
          <div class="t-dom">${esc(t.dom_preview)}</div>
        </div>`).join('');
    }

    // 引擎 trace
    const trace = $('trace');
    const steps = d.engine.result.trace;
    $('traceSummary').textContent = `${steps.filter(s => s.ok).length}/${steps.length} 步成功`;
    trace.innerHTML = steps.map((s) => {
      const loc = s.locate
        ? `<span class="step-loc">${esc(s.locate.strategy)}${s.locate.recovered ? ' · 回退恢复' : ''} → ${esc(s.locate.matched)}</span>`
        : '';
      const retry = s.retries ? `<span class="retry">↻ 重试 ${s.retries} 次</span>` : '';
      return `
        <div class="step">
          <span class="${s.ok ? 'ok' : 'bad'}">${s.ok ? '✓' : '✗'}</span>
          <div class="step-main">
            <div><span class="step-act">${esc(s.action)}</span> <span class="step-target">${esc(s.target || s.detail)}</span>${retry}</div>
            <div class="step-detail">${esc(s.detail)}${s.error ? ' · ' + esc(s.error) : ''}</div>
            ${loc}
          </div>
        </div>`;
    }).join('');

    // 精简结果
    $('compactInfo').textContent = (d.engine.result.final.changed ? '已更新' : '增量：未变化') +
      ' · ' + m.raw_nodes + ' → ' + m.compact_nodes + ' 节点';
    const final = d.engine.result.final;
    $('result').textContent = final.compact_json || JSON.stringify(final, null, 2);
  }

  // tabs
  document.querySelectorAll('.tab').forEach((tab) => {
    tab.onclick = () => {
      document.querySelectorAll('.tab').forEach((t) => t.classList.toggle('active', t === tab));
      document.querySelectorAll('.code').forEach((c) => c.classList.add('hidden'));
      $('code-' + tab.dataset.tab).classList.remove('hidden');
    };
  });

  $('runBtn').onclick = run;
  loadPresets();
})();
