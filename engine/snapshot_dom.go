package main

// maxSnapshotNodes 限制一次快照返回的元素总数（跨所有 frame），避免超大页面撑爆 token。
const maxSnapshotNodes = 600

// snapshotJS 在页面里构建给 Agent 看的精简结构（替代原先简单的 querySelectorAll）：
//   - 推断语义角色（显式 role 优先，否则按标签/类型推断），只保留有意义的元素；
//   - 穿透 open shadow root；
//   - 用 checkVisibility 判断真实可见性，并整块跳过隐藏分支（keep-alive 旧页面、
//     aria-hidden / inert / hidden 抽屉、opacity:0 / content-visibility:hidden 容器）；
//   - 跳过平移出视口的抽屉/弹层（translateX/translateY ±100%、left:-9999px）；
//   - 附带可访问名、当前值、勾选/禁用状态、链接地址、下拉框选项；
//   - 给每个元素分配稳定的 data-sb-ref（e12 形式），后续 click/input 可直接按 ref 定位；
//     传入 prefix 时（iframe 场景，如 "f2:"）生成带前缀的引用，保证跨 frame 唯一。
//
// 返回值是记录数组，字段用短名以节省 token。
const snapshotJS = `(arg) => {
  const cfg = (typeof arg === 'string') ? { prefix: arg } : (arg || {});
  const prefix = cfg.prefix || '';
  const REF = 'data-sb-ref';
  const MAX_ELEMENTS = 400;
  if (!window.__sbRefSeq) window.__sbRefSeq = 0;
  const clean = (s, n) => String(s == null ? '' : s).replace(/\s+/g, ' ').trim().slice(0, n);
  // jsdom 等环境没有 innerText，统一回退到 textContent。
  const txt = (el) => clean(el.innerText != null ? el.innerText : el.textContent, 80);
  const VALUE_ROLES = new Set(['textbox', 'searchbox', 'combobox', 'listbox', 'spinbutton', 'slider']);
  const implicitRole = (el) => {
    const cls = el.classList || null;
    if (cls) {
      // 自定义下拉（Ant Design Vue / Element Plus）：真正可交互的 input[role=combobox] 是 opacity:0 的，
      // 会被可见性过滤掉；改为把可见的外层 select 容器当作 combobox，点击 ref 即可展开。
      if (cls.contains('ant-select') || cls.contains('el-select')) return 'combobox';
      if (cls.contains('ant-select-item-option') || cls.contains('el-select-dropdown__item')) return 'option';
      // 组件库的全局提示/校验信息通常在无 role 的 div 里，补成 alert 让快照能看到文字。
      if (cls.contains('ant-message-notice-content') || cls.contains('ant-notification-notice') ||
          cls.contains('el-message') || cls.contains('el-notification') ||
          cls.contains('ant-form-item-explain-error')) return 'alert';
    }
    const tag = el.tagName.toLowerCase();
    const type = (el.getAttribute('type') || '').toLowerCase();
    if (tag === 'a') return el.hasAttribute('href') ? 'link' : '';
    if (tag === 'button') return 'button';
    if (tag === 'input') {
      if (type === 'hidden') return '';
      if (type === 'checkbox') return 'checkbox';
      if (type === 'radio') return 'radio';
      if (type === 'range') return 'slider';
      if (type === 'number') return 'spinbutton';
      if (type === 'search') return 'searchbox';
      if (type === 'button' || type === 'submit' || type === 'reset' || type === 'image' || type === 'file') return 'button';
      return 'textbox';
    }
    if (tag === 'select') return el.multiple ? 'listbox' : 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (tag === 'img') return el.getAttribute('alt') ? 'img' : '';
    if (/^h[1-6]$/.test(tag)) return 'heading';
    if (tag === 'main') return 'main';
    if (tag === 'nav') return 'navigation';
    if (tag === 'header') return 'banner';
    if (tag === 'footer') return 'contentinfo';
    if (tag === 'aside') return 'complementary';
    if (tag === 'form') return 'form';
    if (tag === 'table') return 'table';
    if (tag === 'summary') return 'button';
    if (tag === 'details') return 'group';
    if (tag === 'dialog') return 'dialog';
    if (tag === 'iframe') return 'iframe';
    return '';
  };
  const nameOf = (el, role) => {
    const doc = el.ownerDocument;
    const lb = (el.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean)
      .map((id) => { const t = doc.getElementById(id); return t ? txt(t) : ''; }).join(' ');
    if (lb.trim()) return clean(lb, 80);
    const al = el.getAttribute('aria-label');
    if (al) return clean(al, 80);
    if (el.id) {
      const lab = doc.querySelector('label[for="' + CSS.escape(el.id) + '"]');
      if (lab) return txt(lab);
    }
    const wrap = el.closest('label');
    if (wrap) return txt(wrap);
    if (role === 'img') return clean(el.getAttribute('alt'), 80);
    const ph = el.getAttribute('placeholder');
    if (ph) return clean(ph, 80);
    const title = el.getAttribute('title');
    if (title) return clean(title, 80);
    return clean(el.innerText || el.value || el.textContent, 80);
  };
  const composedParent = (n) => {
    if (!n) return null;
    if (n.parentElement) return n.parentElement;
    const rn = n.getRootNode && n.getRootNode();
    return rn && rn.host ? rn.host : null;
  };
  // 整块隐藏的分支：直接跳过子树（keep-alive 的旧页面、隐藏抽屉、aria-hidden 背景层）。
  // visibility:hidden 不在这里跳过——子元素仍可显式设置 visibility:visible 覆盖。
  const hiddenBranch = (el) => {
    if (!el || el.nodeType !== 1) return false;
    if (el.hasAttribute('hidden') || el.hasAttribute('inert')) return true;
    // 正在播放退场动画的弹窗/抽屉（antd zoom-leave / element fade-leave 等）已经不可交互，
    // 不进入快照，避免提交成功后仍返回「确定/取消」等即将消失的控件。
    const cls = typeof el.className === 'string' ? el.className : '';
    if (/(^|\s)(ant-[a-z0-9-]+-leave|el-[a-z0-9-]+-leave)(\s|$)/.test(cls)) return true;
    if (el.getAttribute('aria-hidden') === 'true') return true;
    const cs = getComputedStyle(el);
    if (cs.display === 'none') return true;
    if (cs.contentVisibility === 'hidden') return true;
    if (cs.opacity === '0') return true;
    return false;
  };
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    try {
      if (typeof el.checkVisibility === 'function' &&
          !el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
    } catch (e) {}
    const vw = window.innerWidth || document.documentElement.clientWidth || 0;
    const vh = window.innerHeight || document.documentElement.clientHeight || 0;
    // 横向完全在视口外：只跳过平移/定位于窗口外的抽屉与离屏控件（transform/position fixed/absolute
    // 或 left:-9999px）；普通宽表格横向滚动的内容（如右侧操作列）仍然保留，否则按钮会从快照里消失。
    if (vw > 0 && (r.right <= 0 || r.left >= vw)) {
      let shifted = false;
      for (let n = el; n && n.nodeType === 1; n = composedParent(n)) {
        const cs = getComputedStyle(n);
        if (cs.position === 'fixed' || cs.position === 'absolute' || (cs.transform && cs.transform !== 'none')) {
          shifted = true;
          break;
        }
      }
      if (shifted || r.left < -1000) return false;
    }
    // fixed 抽屉/弹层完全在视口上下之外：translateY(±100%) 的顶部/底部抽屉。
    let fixed = false;
    for (let n = el; n && n.nodeType === 1; n = composedParent(n)) {
      const cs = getComputedStyle(n);
      if (cs.position === 'fixed') { fixed = true; break; }
    }
    if (fixed && vh > 0 && (r.bottom <= 0 || r.top >= vh)) return false;
    // 文档坐标完全在页面范围之外（绝对定位的离屏抽屉/弹层）；首屏下方的正常内容仍保留。
    const docH = Math.max(document.documentElement.scrollHeight || 0, document.body ? document.body.scrollHeight : 0);
    if (docH > 0) {
      const docTop = r.top + window.scrollY;
      const docBottom = r.bottom + window.scrollY;
      if (docBottom <= 0 || docTop >= docH) return false;
    }
    return true;
  };
  const out = [];
  const seen = new Set();
  const walk = (root) => {
    const kids = root.children || [];
    for (let i = 0; i < kids.length; i++) {
      if (out.length >= MAX_ELEMENTS) return;
      const el = kids[i];
      if (seen.has(el)) continue;
      seen.add(el);
      const shadow = el.shadowRoot;
      if (hiddenBranch(el)) continue;
      const role = ((el.getAttribute('role') || '') || implicitRole(el)).toLowerCase();
      if (role && role !== 'presentation' && role !== 'none' && role !== 'generic' && isVisible(el)) {
        let ref = el.getAttribute(REF);
        if (!ref) {
          ref = prefix + 'e' + (++window.__sbRefSeq);
          el.setAttribute(REF, ref);
        }
        const isCustomSelect = !!(el.classList && (el.classList.contains('ant-select') || el.classList.contains('el-select')));
        const rec = {
          r: ref, ro: role, tag: el.tagName.toLowerCase(), n: nameOf(el, role),
          ph: clean(el.getAttribute('placeholder'), 60),
          ty: clean(el.getAttribute('type'), 20),
          href: clean(el.getAttribute('href'), 120),
          dis: !!el.disabled || el.getAttribute('aria-disabled') === 'true',
        };
        const formLabel = () => {
          const fi = el.closest('.ant-form-item, .el-form-item');
          if (!fi) return '';
          const labEl = fi.querySelector('.ant-form-item-label, .el-form-item__label');
          return labEl ? clean(labEl.innerText || labEl.textContent, 60) : '';
        };
        if (!isCustomSelect && /^(textbox|searchbox|combobox|spinbutton|slider|switch|checkbox|radio)$/.test(role)) {
          const fl = formLabel();
          if (fl) rec.n = fl;
        }
        if (isCustomSelect) {
          const label = formLabel();
          const phEl = el.querySelector('.ant-select-selection-placeholder');
          const selEl = el.querySelector('.ant-select-selection-item');
          const selTxt = clean(selEl ? (selEl.innerText || selEl.textContent) : '', 80);
          const phTxt = clean(phEl ? (phEl.innerText || phEl.textContent) : '', 60);
          rec.n = label || selTxt || phTxt || rec.n;
          if (phTxt) rec.ph = phTxt;
          if (selTxt) rec.v = selTxt;
          if (el.classList.contains('ant-select-disabled') || el.classList.contains('is-disabled')) rec.dis = true;
        }
        if (role === 'option') {
          rec.n = clean(el.getAttribute('title') || el.innerText || el.textContent, 80);
          if (el.getAttribute('aria-selected') === 'true' || el.classList.contains('ant-select-item-option-selected')) rec.ck = true;
        }
        if (VALUE_ROLES.has(role) && typeof el.value === 'string' && el.value && !isCustomSelect) rec.v = clean(el.value, 60);
        if (role === 'checkbox' || role === 'radio' || role === 'switch') rec.ck = !!el.checked;
        if (rec.tag === 'select') {
          const os = Array.from(el.options || []).map((o) => (o.value || o.text || '').trim())
            .filter(Boolean).slice(0, 15);
          if (os.length) rec.tx = os.join('|');
        }
        out.push(rec);
      }
      if (shadow) walk(shadow);
      if (el.children && el.children.length) walk(el);
    }
  };
  let start = document.documentElement || document;
  if (cfg.dialogOnly) {
    // 只扫描最上层可见的模态框：语义定位在弹窗打开时优先在弹窗内找同名控件，
    // 避免「标题」「类型」「状态」等被背景页面上的筛选框或同名字段抢走。
    const ds = Array.from(document.querySelectorAll('[role="dialog"], [aria-modal="true"], .ant-modal, .el-dialog')).filter((el) => {
      const r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) return false;
      const cs = getComputedStyle(el);
      if (cs.display === 'none' || cs.visibility === 'hidden' || cs.opacity === '0') return false;
      return true;
    });
    if (!ds.length) return [];
    start = ds[ds.length - 1];
  }
  walk(start);
  return out;
}`
