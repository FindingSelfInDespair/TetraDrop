import './style.css';
import {
  GetState,
  RefreshNetworks,
  SetWindowTheme,
  OpenURL,
  OpenSaveFolder,
  OpenFileInSystem,
  FixFirewall,
  ChooseSaveFolder,
  PickFilesToShare,
  PickFolderToShare,
  AddSharedPaths,
  AddClipboardImage,
  RemoveSharedFile,
  ClearSharedFiles,
  RenameReceivedFile,
  DeleteReceivedFile,
  ReshareReceivedFile,
  SendChatMessage,
  ClearChat,
  ClearLogs,
  SelectNetworkIP,
  RegenerateToken,
  SetOptions,
} from '../wailsjs/go/main/App';
import { EventsOn, OnFileDrop } from '../wailsjs/runtime/runtime';

const el = (id) => document.getElementById(id);

const TEXT_EXTS = ['.txt', '.md', '.log', '.json', '.csv', '.xml', '.ini', '.yaml', '.yml', '.py', '.go', '.js', '.ts', '.html', '.css', '.bat', '.ps1', '.sql'];

const SVG = {
  open: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><polyline points="15 3 21 3 21 9"/><line x1="10" y1="14" x2="21" y2="3"/></svg>`,
  share: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><polyline points="16 6 12 2 8 6"/><line x1="12" y1="2" x2="12" y2="15"/></svg>`,
  edit: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z"/></svg>`,
  trash: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/></svg>`,
  close: `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>`,
};

let currentMode = localStorage.getItem('td-mode') || 'simple';
let currentTheme = localStorage.getItem('td-theme') || 'dark';
let activeTab = 'files';
let appState = null;
let editingId = null;
let confirmDeleteId = null;
let hideBannerTimer = null;
let previewFilePath = '';
let previewFileId = '';
let logsHydrated = false;

let lastSharedKey = '';
let lastReceivedKey = '';
let lastChatKey = '';
let lastNetKey = '';
let firstRender = true;
const seenIds = new Set();
const renderedShared = new Map();
const renderedReceived = new Map();

function isTextFile(name) {
  const low = (name || '').toLowerCase();
  return TEXT_EXTS.some((e) => low.endsWith(e));
}

function fmtBytes(b) {
  if (b < 1024) return b + ' Б';
  if (b < 1048576) return (b / 1024).toFixed(1) + ' КБ';
  if (b < 1073741824) return (b / 1048576).toFixed(1) + ' МБ';
  return (b / 1073741824).toFixed(2) + ' ГБ';
}

const SoundFX = {
  ctx: null,
  play(kind) {
    if (!appState || !appState.soundEnabled) return;
    try {
      const AC = window.AudioContext || window.webkitAudioContext;
      if (!AC) return;
      if (!this.ctx) this.ctx = new AC();
      if (this.ctx.state === 'suspended') this.ctx.resume().catch(() => {});

      const now = this.ctx.currentTime;
      let notes = [659.25, 987.77];
      if (kind === 'file') notes = [587.33, 880, 1174.66];
      if (kind === 'tap') notes = [523.25, 659.25];

      notes.forEach((freq, idx) => {
        const osc = this.ctx.createOscillator();
        const gain = this.ctx.createGain();
        osc.type = 'sine';
        const t0 = now + idx * 0.075;
        osc.frequency.setValueAtTime(freq, t0);
        gain.gain.setValueAtTime(0.0001, t0);
        gain.gain.exponentialRampToValueAtTime(kind === 'tap' ? 0.035 : 0.06, t0 + 0.025);
        gain.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.36);
        osc.connect(gain);
        gain.connect(this.ctx.destination);
        osc.start(t0);
        osc.stop(t0 + 0.38);
      });
    } catch (_) {}
  },
};

function showToast(title, body, isErr = false) {
  const stack = el('toastStack');
  const item = document.createElement('div');
  item.className = 'toast-item' + (isErr ? ' err' : '');
  const s = document.createElement('strong');
  s.textContent = title;
  const p = document.createElement('span');
  p.textContent = body;
  item.append(s, p);
  stack.appendChild(item);
  setTimeout(() => {
    item.classList.add('hiding');
    setTimeout(() => item.remove(), 260);
  }, 3300);
}

async function copyToClipboard(txt) {
  try {
    await navigator.clipboard.writeText(txt);
    return true;
  } catch (_) {
    return false;
  }
}

function appendTextWithLinks(container, text) {
  const re = /(https?:\/\/[^\s<>"'`]+)/g;
  let last = 0;
  let m;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) {
      container.appendChild(document.createTextNode(text.slice(last, m.index)));
    }
    const rawUrl = m[0];
    const cleanUrl = rawUrl.replace(/[),.!?;:]+$/, '');
    const trail = rawUrl.slice(cleanUrl.length);
    const a = document.createElement('a');
    a.className = 'chat-link';
    a.href = '#';
    a.textContent = cleanUrl;
    a.onclick = (e) => {
      e.preventDefault();
      OpenURL(cleanUrl);
    };
    container.appendChild(a);
    if (trail) container.appendChild(document.createTextNode(trail));
    last = re.lastIndex;
  }
  if (last < text.length) {
    container.appendChild(document.createTextNode(text.slice(last)));
  }
}

function applyTheme(theme) {
  currentTheme = theme;
  document.documentElement.setAttribute('data-theme', theme === 'light' ? 'light' : 'dark');
  localStorage.setItem('td-theme', theme);
  SetWindowTheme(theme).catch(() => {});
}

function setMode(mode) {
  currentMode = mode;
  localStorage.setItem('td-mode', mode);
  el('modeSwitch').setAttribute('data-mode', mode);
  document.querySelectorAll('.mode-btn').forEach((b) => b.classList.toggle('active', b.dataset.target === mode));

  if (mode === 'pro') {
    el('simpleView').classList.add('hidden');
    el('proView').classList.remove('hidden');
    el('modeFootLabel').textContent = 'Профессиональный режим';
  } else {
    el('proView').classList.add('hidden');
    el('simpleView').classList.remove('hidden');
    el('modeFootLabel').textContent = 'Обычный режим';
  }
}

function setWorkspaceTab(tab) {
  activeTab = tab;
  document.querySelectorAll('.ws-tab').forEach((b) => b.classList.toggle('active', b.dataset.tab === tab));

  if (tab === 'chat') {
    el('tabFiles').classList.add('hidden');
    el('tabChat').classList.remove('hidden');
    el('filesHeaderActions').classList.add('hidden');
    el('chatHeaderActions').classList.remove('hidden');
    el('chatUnreadDot').classList.add('hidden');
    el('chatFeed').scrollTop = el('chatFeed').scrollHeight;
  } else {
    el('tabChat').classList.add('hidden');
    el('tabFiles').classList.remove('hidden');
    el('chatHeaderActions').classList.add('hidden');
    el('filesHeaderActions').classList.remove('hidden');
  }
}

function appendLog(text, level = 'info', explicitTime = null) {
  const box = el('proLogBox');
  const line = document.createElement('div');
  line.className = `log-line log-${level}`;
  const time = explicitTime || new Date().toLocaleTimeString('ru-RU', { hour12: false });
  line.textContent = `[${time}] ${text}`;
  box.appendChild(line);
  while (box.children.length > 300) {
    box.firstChild.remove();
  }
  box.scrollTop = box.scrollHeight;
}

function mediaURL(id) {
  if (!appState) return '';
  return `${appState.localBaseURL}/local/media?id=${encodeURIComponent(id)}&k=${encodeURIComponent(appState.localKey)}`;
}

function thumbURL(id) {
  if (!appState) return '';
  return `${appState.localBaseURL}/local/thumb?id=${encodeURIComponent(id)}&k=${encodeURIComponent(appState.localKey)}`;
}

function createThumb(item, pathForModal) {
  const thumb = document.createElement('div');
  const cat = item.category || 'other';
  thumb.className = `thumb cat-${cat}`;

  if (cat === 'image') {
    const img = document.createElement('img');
    img.loading = 'lazy';
    img.decoding = 'async';
    img.src = thumbURL(item.id);
    thumb.appendChild(img);
  } else if (cat === 'video') {
    const vid = document.createElement('video');
    vid.src = mediaURL(item.id) + '#t=0.5';
    vid.muted = true;
    vid.preload = 'metadata';
    const tag = document.createElement('span');
    tag.className = 'thumb-vid-tag';
    tag.textContent = '▶';
    thumb.appendChild(vid);
    thumb.appendChild(tag);
  } else if (item.isDir) {
    thumb.textContent = 'ZIP';
  } else {
    thumb.textContent = item.ext || 'FILE';
  }

  if (!item.isDir) {
    thumb.classList.add('clickable');
    thumb.title = 'Нажми для предпросмотра';
    thumb.onclick = () => openPreviewModal(item, pathForModal);
  }
  return thumb;
}

function releaseMediaIn(container) {
  if (!container) return;
  container.querySelectorAll('video, audio').forEach((m) => {
    m.pause();
    m.removeAttribute('src');
    m.load();
  });
}

async function releaseFileHandles(id, rowEl) {
  if (previewFileId === id && el('previewModal').classList.contains('is-open')) {
    closePreviewModal();
  }
  if (rowEl) releaseMediaIn(rowEl);
  await new Promise((r) => setTimeout(r, 40));
}

async function openPreviewModal(item, sysPath) {
  previewFilePath = sysPath;
  previewFileId = item.id;
  el('previewTitle').textContent = item.name;
  const stage = el('previewStage');
  stage.innerHTML = '';

  const url = mediaURL(item.id);
  const cat = item.category || 'other';

  if (cat === 'image') {
    const img = document.createElement('img');
    img.src = url;
    stage.appendChild(img);
  } else if (cat === 'video') {
    const vid = document.createElement('video');
    vid.src = url;
    vid.controls = true;
    vid.autoplay = true;
    vid.onerror = () => {
      stage.innerHTML = `<div class="preview-info-box"><div class="preview-big-badge cat-video">${escapeHtml(item.ext)}</div><p>Этот видеокодек не поддерживается встроенным плеером. Нажми «Открыть в системе».</p></div>`;
    };
    stage.appendChild(vid);
  } else if (cat === 'audio') {
    const box = document.createElement('div');
    box.className = 'audio-preview-card';
    box.innerHTML = `<div class="eq-bars"><span></span><span></span><span></span><span></span><span></span></div>`;
    const au = document.createElement('audio');
    au.src = url;
    au.controls = true;
    au.autoplay = true;
    box.appendChild(au);
    stage.appendChild(box);
  } else if (cat === 'pdf') {
    const frame = document.createElement('iframe');
    frame.className = 'preview-pdf';
    frame.src = url + '#toolbar=1';
    stage.appendChild(frame);
  } else if (isTextFile(item.name)) {
    const pre = document.createElement('pre');
    pre.className = 'preview-text';
    pre.textContent = 'Загрузка содержимого...';
    stage.appendChild(pre);
    try {
      const resp = await fetch(url, { headers: { Range: 'bytes=0-262143' } });
      const txt = await resp.text();
      const truncated = resp.status === 206 || txt.length > 250000;
      const viewTxt = txt.length > 250000 ? txt.slice(0, 250000) : txt;
      pre.textContent = truncated ? viewTxt + '\n\n... (показаны первые 250 КБ)' : viewTxt;
    } catch (_) {
      pre.textContent = 'Не удалось прочитать файл.';
    }
  } else {
    stage.innerHTML = `
      <div class="preview-info-box">
        <div class="preview-big-badge cat-${cat}">${escapeHtml(item.ext || 'FILE')}</div>
        <strong>${escapeHtml(item.name)}</strong>
        <p>Размер: ${fmtBytes(item.size)}. Нажми «Открыть в системе», чтобы запустить файл в Windows.</p>
      </div>
    `;
  }

  el('previewModal').classList.add('is-open');
}

function closePreviewModal() {
  const modal = el('previewModal');
  const stage = el('previewStage');
  releaseMediaIn(stage);
  previewFileId = '';
  modal.classList.remove('is-open');
  setTimeout(() => { stage.innerHTML = ''; }, 240);
}

function buildSharedRow(f, isNew) {
  const row = document.createElement('div');
  row.className = 'item-row' + (isNew ? ' is-new' : '');
  row.dataset.id = f.id;
  row.appendChild(createThumb(f, f.path));

  const info = document.createElement('div');
  info.className = 'item-info';
  info.innerHTML = `
    <div class="item-name">${escapeHtml(f.name)}${f.isDir ? ' (ZIP)' : ''}</div>
    <div class="item-sub">${f.isDir ? `${f.fileCount} файл(ов) • ` : ''}${fmtBytes(f.size)}</div>
  `;

  const acts = document.createElement('div');
  acts.className = 'row-actions always';
  const del = document.createElement('button');
  del.className = 'act-btn danger';
  del.innerHTML = SVG.close;
  del.title = 'Убрать';
  del.onclick = async () => {
    releaseMediaIn(row);
    renderState(await RemoveSharedFile(f.id));
  };
  acts.appendChild(del);

  row.append(info, acts);
  return row;
}

function updateReceivedRowControls(row, f) {
  const info = row.querySelector('.item-info');
  const existingControls = row.querySelector('.row-actions, .del-confirm');
  if (existingControls) existingControls.remove();

  info.innerHTML = '';
  if (editingId === f.id) {
    const inp = document.createElement('input');
    inp.className = 'rename-input';
    inp.value = f.name;
    let submitting = false;

    const commitRename = async () => {
      if (submitting) return;
      submitting = true;
      const val = inp.value;
      editingId = null;
      await releaseFileHandles(f.id, row);
      renderState(await RenameReceivedFile(f.id, val));
    };

    const cancelRename = () => {
      if (submitting) return;
      submitting = true;
      editingId = null;
      renderState(appState);
    };

    inp.onkeydown = async (e) => {
      if (e.key === 'Enter') {
        e.preventDefault();
        await commitRename();
      } else if (e.key === 'Escape') {
        e.preventDefault();
        cancelRename();
      }
    };
    inp.onblur = () => cancelRename();
    info.appendChild(inp);
    setTimeout(() => { inp.focus(); inp.select(); }, 10);
  } else {
    info.innerHTML = `
      <div class="item-name">${escapeHtml(f.name)}</div>
      <div class="item-sub">${fmtBytes(f.size)} • ${f.receivedAt}</div>
    `;
  }

  if (confirmDeleteId === f.id) {
    const wrap = document.createElement('div');
    wrap.className = 'del-confirm';

    const b1 = document.createElement('button');
    b1.className = 'del-pill list';
    b1.textContent = 'Из списка';
    b1.onclick = async () => {
      confirmDeleteId = null;
      releaseMediaIn(row);
      renderState(await DeleteReceivedFile(f.id, false));
    };

    const b2 = document.createElement('button');
    b2.className = 'del-pill disk';
    b2.textContent = 'С диска';
    b2.onclick = async () => {
      confirmDeleteId = null;
      await releaseFileHandles(f.id, row);
      renderState(await DeleteReceivedFile(f.id, true));
    };

    const b3 = document.createElement('button');
    b3.className = 'del-pill cancel';
    b3.innerHTML = SVG.close;
    b3.onclick = () => { confirmDeleteId = null; renderState(appState); };

    wrap.append(b1, b2, b3);
    row.appendChild(wrap);
  } else {
    const acts = document.createElement('div');
    acts.className = 'row-actions';

    const openBtn = document.createElement('button');
    openBtn.className = 'act-btn';
    openBtn.title = 'Открыть в Windows';
    openBtn.innerHTML = SVG.open;
    openBtn.onclick = () => OpenFileInSystem(f.path);

    const shareBtn = document.createElement('button');
    shareBtn.className = 'act-btn';
    shareBtn.title = 'Отправить обратно на телефон';
    shareBtn.innerHTML = SVG.share;
    shareBtn.onclick = async () => {
      SoundFX.play('tap');
      renderState(await ReshareReceivedFile(f.id));
      showToast('Добавлено на телефон', f.name);
    };

    const renBtn = document.createElement('button');
    renBtn.className = 'act-btn';
    renBtn.title = 'Переименовать';
    renBtn.innerHTML = SVG.edit;
    renBtn.onclick = () => { editingId = f.id; confirmDeleteId = null; renderState(appState); };

    const delBtn = document.createElement('button');
    delBtn.className = 'act-btn danger';
    delBtn.title = 'Удалить';
    delBtn.innerHTML = SVG.trash;
    delBtn.onclick = () => { confirmDeleteId = f.id; editingId = null; renderState(appState); };

    acts.append(openBtn, shareBtn, renBtn, delBtn);
    row.appendChild(acts);
  }
}

function renderState(s) {
  if (!s) return;
  appState = s;

  if (!logsHydrated && s.logs && s.logs.length) {
    logsHydrated = true;
    const box = el('proLogBox');
    box.innerHTML = '';
    s.logs.forEach((l) => appendLog(l.text, l.level, l.time));
  }

  if (el('qrImg').src !== s.qrBase64) el('qrImg').src = s.qrBase64;
  el('qrUrlText').textContent = s.url;
  if (el('qrZoomImg').src !== s.qrBase64) el('qrZoomImg').src = s.qrBase64;
  el('qrZoomUrl').textContent = s.url;

  const chip = el('connStatusChip');
  const beam = el('qrBeam');
  if (s.connectedCount > 0) {
    chip.className = 'status-chip online';
    el('connStatusText').textContent = s.connectedLabel;
    beam.classList.add('is-hidden');
  } else {
    chip.className = 'status-chip waiting';
    el('connStatusText').textContent = 'Ожидание телефона';
    beam.classList.remove('is-hidden');
  }

  el('vpnHintPill').classList.toggle('hidden', !s.vpnDetected);
  el('soundIconOn').classList.toggle('hidden', !s.soundEnabled);
  el('soundIconOff').classList.toggle('hidden', s.soundEnabled);

  const totalFiles = (s.shared ? s.shared.length : 0) + (s.received ? s.received.length : 0);
  el('filesCountBadge').textContent = totalFiles;
  el('filesCountBadge').classList.toggle('hidden', totalFiles === 0);

  el('saveDirText').textContent = s.saveDir;
  el('tokenToggle').checked = s.requireToken;
  el('persistTokenToggle').checked = s.persistToken;
  el('trayToggle').checked = s.minimizeToTray;

  // Сети в Профи
  const netKey = JSON.stringify(s.networks) + s.selectedIP;
  if (netKey !== lastNetKey) {
    lastNetKey = netKey;
    const netList = el('netList');
    netList.innerHTML = '';
    (s.networks || []).forEach((n) => {
      const btn = document.createElement('button');
      btn.className = 'net-item' + (n.ip === s.selectedIP ? ' active' : '');
      btn.innerHTML = `
        <div class="net-left">
          <div class="net-name">${escapeHtml(n.name)}</div>
          <div class="net-ip">${escapeHtml(n.ip)}</div>
        </div>
        <span class="net-tag">${n.isVirtual ? 'VPN/Вирт.' : 'Wi-Fi/LAN'}</span>
      `;
      btn.onclick = async () => renderState(await SelectNetworkIP(n.ip));
      netList.appendChild(btn);
    });
  }

  // На телефон (точечное обновление DOM без моргания миниатюр)
  const shared = s.shared || [];
  const sharedKey = JSON.stringify(shared);
  if (sharedKey !== lastSharedKey) {
    lastSharedKey = sharedKey;
    const sharedBox = el('sharedList');
    el('clearSharedBtn').classList.toggle('hidden', !shared.length);

    if (!shared.length) {
      renderedShared.forEach((entry) => releaseMediaIn(entry.node));
      renderedShared.clear();
      sharedBox.innerHTML = '<div class="empty-drop">Перетащите сюда файлы или папки, чтобы скачать их с телефона</div>';
    } else {
      const emptyEl = sharedBox.querySelector('.empty-drop');
      if (emptyEl) emptyEl.remove();

      const nextIds = new Set(shared.map((x) => x.id));
      for (const [id, entry] of renderedShared.entries()) {
        if (!nextIds.has(id)) {
          releaseMediaIn(entry.node);
          entry.node.remove();
          renderedShared.delete(id);
        }
      }

      shared.forEach((f, idx) => {
        const sig = `${f.name}|${f.size}|${f.fileCount}|${f.path}`;
        const existing = renderedShared.get(f.id);
        let node;
        if (existing && existing.sig === sig) {
          node = existing.node;
        } else {
          const isNew = !firstRender && !seenIds.has(f.id);
          seenIds.add(f.id);
          node = buildSharedRow(f, isNew);
          if (existing) {
            releaseMediaIn(existing.node);
            existing.node.replaceWith(node);
          }
          renderedShared.set(f.id, { sig, node });
        }
        if (sharedBox.children[idx] !== node) {
          sharedBox.insertBefore(node, sharedBox.children[idx] || null);
        }
      });
    }
  }

  // Получено с телефона (миниатюры не пересоздаются при переименовании/подтверждении удаления)
  const received = s.received || [];
  const recKey = JSON.stringify(received) + '|' + editingId + '|' + confirmDeleteId;
  if (recKey !== lastReceivedKey) {
    lastReceivedKey = recKey;
    const recBox = el('receivedList');

    if (!received.length) {
      renderedReceived.forEach((entry) => releaseMediaIn(entry.node));
      renderedReceived.clear();
      recBox.innerHTML = '<div class="empty-msg">Файлы, отправленные с телефона, появятся здесь</div>';
    } else {
      const emptyEl = recBox.querySelector('.empty-msg');
      if (emptyEl) emptyEl.remove();

      const nextIds = new Set(received.map((x) => x.id));
      for (const [id, entry] of renderedReceived.entries()) {
        if (!nextIds.has(id)) {
          releaseMediaIn(entry.node);
          entry.node.remove();
          renderedReceived.delete(id);
        }
      }

      received.forEach((f, idx) => {
        const fileSig = `${f.name}|${f.size}|${f.path}|${f.category}`;
        const modeSig = `${editingId === f.id ? 'E' : ''}:${confirmDeleteId === f.id ? 'D' : ''}`;
        const existing = renderedReceived.get(f.id);
        let row;

        if (existing && existing.fileSig === fileSig) {
          row = existing.node;
          if (existing.modeSig !== modeSig) {
            updateReceivedRowControls(row, f);
            existing.modeSig = modeSig;
          }
        } else {
          const isNew = !firstRender && !seenIds.has(f.id);
          seenIds.add(f.id);
          row = document.createElement('div');
          row.className = 'item-row' + (isNew ? ' is-new' : '');
          row.dataset.id = f.id;
          row.appendChild(createThumb(f, f.path));
          const info = document.createElement('div');
          info.className = 'item-info';
          row.appendChild(info);
          updateReceivedRowControls(row, f);
          if (existing) {
            releaseMediaIn(existing.node);
            existing.node.replaceWith(row);
          }
          renderedReceived.set(f.id, { fileSig, modeSig, node: row });
        }

        if (recBox.children[idx] !== row) {
          recBox.insertBefore(row, recBox.children[idx] || null);
        }
      });
    }
  }

  // Чат
  const msgs = s.messages || [];
  const chatKey = JSON.stringify(msgs);
  if (chatKey !== lastChatKey) {
    lastChatKey = chatKey;
    el('clearChatBtn').classList.toggle('hidden', msgs.length === 0);
    const feed = el('chatFeed');
    feed.innerHTML = '';

    if (!msgs.length) {
      feed.innerHTML = '<div class="empty-msg">Отправляйте сюда ссылки и заметки между ПК и телефоном</div>';
    } else {
      let hasNewFromPhone = false;
      msgs.forEach((m) => {
        const isNew = !firstRender && !seenIds.has(m.id);
        if (isNew && m.sender === 'phone') hasNewFromPhone = true;
        seenIds.add(m.id);

        const card = document.createElement('div');
        card.className = `chat-msg ${m.sender}` + (isNew ? ' is-new' : '');

        const head = document.createElement('div');
        head.className = 'chat-msg-head';
        head.innerHTML = `<span>${m.sender === 'pc' ? 'Компьютер' : escapeHtml(m.device)}</span><span>${escapeHtml(m.time)}</span>`;

        const row = document.createElement('div');
        row.className = 'chat-msg-row';
        const txt = document.createElement('div');
        txt.className = 'chat-txt';
        appendTextWithLinks(txt, m.text);

        const cp = document.createElement('button');
        cp.className = 'btn-inline';
        cp.textContent = 'Копировать';
        cp.onclick = async () => {
          if (await copyToClipboard(m.text)) {
            cp.textContent = 'Готово';
            setTimeout(() => (cp.textContent = 'Копировать'), 1100);
          }
        };

        row.append(txt, cp);
        card.append(head, row);
        feed.appendChild(card);
      });
      feed.scrollTop = feed.scrollHeight;
      if (hasNewFromPhone && activeTab !== 'chat') {
        el('chatUnreadDot').classList.remove('hidden');
      }
    }
  }

  firstRender = false;
}

function escapeHtml(str) {
  return String(str)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;')
    .replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

EventsOn('drop:state-updated', (s) => renderState(s));
EventsOn('drop:log', (ev) => {
  logsHydrated = true;
  appendLog(ev.text, ev.level, ev.time);
});
EventsOn('drop:notify', (ev) => {
  SoundFX.play(ev.kind === 'chat' ? 'chat' : 'file');
  showToast(ev.title, ev.body);
});
EventsOn('drop:transfer-progress', (ev) => {
  const banner = el('liveTransferBanner');
  const fill = el('liveTransferFill');
  if (ev.percent < 0) {
    clearTimeout(hideBannerTimer);
    banner.classList.add('hidden');
    fill.style.width = '0%';
    return;
  }
  if (ev.percent >= 100) {
    fill.style.width = '100%';
    clearTimeout(hideBannerTimer);
    hideBannerTimer = setTimeout(() => banner.classList.add('hidden'), 1100);
    return;
  }
  clearTimeout(hideBannerTimer);
  banner.classList.remove('hidden');
  fill.classList.toggle('dl', ev.direction === 'download');
  el('liveTransferName').textContent = (ev.direction === 'download' ? 'Отдача: ' : 'Приём: ') + ev.fileName;
  el('liveTransferSpeed').textContent = `${ev.speedMBs.toFixed(1)} МБ/с`;
  fill.style.width = `${ev.percent}%`;
});

let dragCounter = 0;
function hasDragFiles(e) {
  const types = e.dataTransfer && e.dataTransfer.types;
  return types && Array.from(types).includes('Files');
}
function resetDragOverlay() {
  dragCounter = 0;
  el('dragOverlay').classList.remove('is-open');
}

window.addEventListener('dragenter', (e) => {
  if (!hasDragFiles(e)) return;
  e.preventDefault();
  dragCounter++;
  el('dragOverlay').classList.add('is-open');
});
window.addEventListener('dragleave', (e) => {
  if (dragCounter <= 0) return;
  dragCounter--;
  if (dragCounter <= 0) resetDragOverlay();
});
window.addEventListener('dragover', (e) => {
  if (hasDragFiles(e)) e.preventDefault();
});
window.addEventListener('drop', (e) => {
  e.preventDefault();
  resetDragOverlay();
});
window.addEventListener('blur', resetDragOverlay);

window.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') {
    resetDragOverlay();
    if (el('qrZoomModal').classList.contains('is-open')) {
      el('qrZoomModal').classList.remove('is-open');
    }
    if (el('previewModal').classList.contains('is-open')) {
      closePreviewModal();
    }
  }
});

window.addEventListener('paste', (e) => {
  const items = e.clipboardData && e.clipboardData.items;
  if (!items) return;
  for (const it of items) {
    if (it.kind === 'file' && it.type.startsWith('image/')) {
      const file = it.getAsFile();
      if (!file) continue;
      e.preventDefault();
      const reader = new FileReader();
      reader.onload = async () => {
        if (typeof reader.result === 'string') {
          setWorkspaceTab('files');
          SoundFX.play('tap');
          renderState(await AddClipboardImage(reader.result));
          showToast('Скриншот из буфера', 'Добавлен для отправки на телефон');
        }
      };
      reader.readAsDataURL(file);
      return;
    }
  }
});

window.addEventListener('DOMContentLoaded', async () => {
  applyTheme(currentTheme);
  setMode(currentMode);

  OnFileDrop((x, y, paths) => {
    resetDragOverlay();
    if (paths && paths.length > 0) {
      setWorkspaceTab('files');
      SoundFX.play('tap');
      AddSharedPaths(paths);
    }
  }, true);

  document.querySelectorAll('.mode-btn').forEach((b) => {
    b.addEventListener('click', () => setMode(b.dataset.target));
  });
  document.querySelectorAll('.ws-tab').forEach((b) => {
    b.addEventListener('click', () => setWorkspaceTab(b.dataset.tab));
  });

  el('themeBtn').addEventListener('click', () => applyTheme(currentTheme === 'dark' ? 'light' : 'dark'));
  el('refreshNetBtn').addEventListener('click', async () => {
    const btn = el('refreshNetBtn');
    btn.classList.add('spinning');
    renderState(await RefreshNetworks());
    setTimeout(() => btn.classList.remove('spinning'), 650);
  });

  el('soundBtn').addEventListener('click', async () => {
    if (!appState) return;
    const next = !appState.soundEnabled;
    renderState(await SetOptions(appState.requireToken, appState.persistToken, appState.minimizeToTray, next));
    if (next) SoundFX.play('tap');
  });

  el('qrZoomTrigger').addEventListener('click', () => el('qrZoomModal').classList.add('is-open'));
  el('closeQrZoomBtn').addEventListener('click', () => el('qrZoomModal').classList.remove('is-open'));
  el('qrZoomModal').addEventListener('click', (e) => {
    if (e.target === el('qrZoomModal')) el('qrZoomModal').classList.remove('is-open');
  });

  el('closePreviewBtn').addEventListener('click', closePreviewModal);
  el('previewOpenSysBtn').addEventListener('click', () => OpenFileInSystem(previewFilePath));
  el('previewModal').addEventListener('click', (e) => {
    if (e.target === el('previewModal')) closePreviewModal();
  });

  el('copyUrlBtn').addEventListener('click', async () => {
    if (await copyToClipboard(el('qrUrlText').textContent)) {
      el('copyUrlBtn').textContent = 'Готово';
      setTimeout(() => (el('copyUrlBtn').textContent = 'Копировать'), 1200);
    }
  });

  el('pickFilesBtn').addEventListener('click', async () => {
    const prevCount = (appState && appState.shared) ? appState.shared.length : 0;
    const res = await PickFilesToShare();
    if (res && res.shared && res.shared.length > prevCount) SoundFX.play('tap');
    renderState(res);
  });
  el('pickFolderBtn').addEventListener('click', async () => {
    const prevCount = (appState && appState.shared) ? appState.shared.length : 0;
    const res = await PickFolderToShare();
    if (res && res.shared && res.shared.length > prevCount) SoundFX.play('tap');
    renderState(res);
  });
  el('clearSharedBtn').addEventListener('click', async () => renderState(await ClearSharedFiles()));
  el('openFolderBtn').addEventListener('click', () => OpenSaveFolder());

  const sendMsg = async () => {
    const inp = el('pcTextInput');
    const val = inp.value.trim();
    if (!val) return;
    inp.value = '';
    SoundFX.play('tap');
    renderState(await SendChatMessage(val));
  };
  el('sendTextBtn').addEventListener('click', sendMsg);
  el('pcTextInput').addEventListener('keydown', (e) => { if (e.key === 'Enter') sendMsg(); });
  el('clearChatBtn').addEventListener('click', async () => renderState(await ClearChat()));

  el('chooseDirBtn').addEventListener('click', async () => renderState(await ChooseSaveFolder()));
  el('fixFirewallBtn').addEventListener('click', async () => {
    try {
      await FixFirewall();
      SoundFX.play('tap');
      showToast('Брандмауэр', 'Правило доступа добавлено');
    } catch (e) {
      const msg = String(e || 'Не удалось настроить');
      appendLog('Ошибка настройки брандмауэра: ' + msg, 'err');
      showToast('Брандмауэр', msg, true);
    }
  });

  const syncOpts = async () => {
    renderState(await SetOptions(
      el('tokenToggle').checked,
      el('persistTokenToggle').checked,
      el('trayToggle').checked,
      appState ? appState.soundEnabled : true
    ));
  };
  el('tokenToggle').addEventListener('change', syncOpts);
  el('persistTokenToggle').addEventListener('change', syncOpts);
  el('trayToggle').addEventListener('change', syncOpts);

  el('regenTokenBtn').addEventListener('click', async () => renderState(await RegenerateToken()));
  el('clearLogBtn').addEventListener('click', async () => {
    el('proLogBox').innerHTML = '';
    await ClearLogs();
  });
  el('authorLink').addEventListener('click', () => OpenURL('https://github.com/FindingSelfInDespair'));

  renderState(await GetState());
});