(function () {
  'use strict';

  function applyTheme(t) {
    if (t !== 'dark' && t !== 'light') return;
    document.documentElement.dataset.theme = t;
    document.documentElement.style.colorScheme = t;
  }
  const params = new URLSearchParams(location.search);
  applyTheme(params.get('theme') === 'dark' ? 'dark' : 'light');
  addEventListener('message', function (e) {
    if (e.source === parent && e.data && (e.data.theme === 'dark' || e.data.theme === 'light')) {
      applyTheme(e.data.theme);
    }
  });

  function readBoot() {
    const el = document.querySelector('meta[name="cdvr-boot"]');
    if (!el || !el.content) return { nonce: '', isOwner: false, channelsURL: '' };
    try { return JSON.parse(atob(el.content)); } catch (_) { return { nonce: '', isOwner: false, channelsURL: '' }; }
  }
  const boot = readBoot();

  let cbSeq = 0;
  const pending = Object.create(null);
  window.__cdvrDone = function (cb, data) {
    const fn = pending[cb];
    if (!fn) return;
    delete pending[cb];
    fn(null, data);
  };

  function encodeB64URL(obj) {
    const bytes = new TextEncoder().encode(JSON.stringify(obj));
    let bin = '';
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }

  function rpc(path) {
    return new Promise(function (resolve, reject) {
      const cb = 'c' + (++cbSeq) + '_' + Math.floor(Math.random() * 100000);
      const script = document.createElement('script');
      const timeoutMs = path.indexOf('act/import_recording/') === 0 ? 180000 : 12000;
      const timer = setTimeout(function () {
        if (!pending[cb]) return;
        delete pending[cb];
        script.remove();
        reject(new Error('Request timed out'));
      }, timeoutMs);
      pending[cb] = function (err, data) {
        clearTimeout(timer);
        script.remove();
        if (err) reject(err);
        else resolve(data);
      };
      script.src = 'rpc/' + path + '/' + cb + '.js';
      script.onerror = function () {
        if (!pending[cb]) return;
        delete pending[cb];
        clearTimeout(timer);
        script.remove();
        reject(new Error('Could not reach plugin'));
      };
      document.head.appendChild(script);
    });
  }

  function act(action, payload) {
    if (!boot.isOwner) return Promise.resolve({ ok: false, error: 'Owner permission required' });
    return rpc('act/' + encodeURIComponent(boot.nonce) + '/' + encodeURIComponent(action) + '/' + encodeB64URL(payload));
  }

  let bridgeSeq = 0;
  const bridgePending = Object.create(null);
  addEventListener('message', function (e) {
    if (e.source !== parent || !e.data || typeof e.data.id !== 'string') return;
    const fn = bridgePending[e.data.id];
    if (!fn) return;
    delete bridgePending[e.data.id];
    fn({ status: e.data.status || 0, body: e.data.body });
  });

  function bridgeAPI(method, path, body) {
    return new Promise(function (resolve, reject) {
      const id = 'br_' + (++bridgeSeq);
      const timer = setTimeout(function () {
        if (!bridgePending[id]) return;
        delete bridgePending[id];
        reject(new Error('HolyArrs request timed out'));
      }, 15000);
      bridgePending[id] = function (res) {
        clearTimeout(timer);
        resolve(res);
      };
      parent.postMessage({ id: id, method: method, path: path, body: body }, '*');
    });
  }

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }

  function toast(msg, kind) {
    const t = document.getElementById('toast');
    if (!t) return;
    t.textContent = msg;
    t.className = 'toast ' + (kind === 'error' ? 'error' : 'ok');
    clearTimeout(t._timer);
    t._timer = setTimeout(function () { t.classList.add('hidden'); }, 4500);
  }

  function fmtDay(unix) {
    const d = new Date(unix * 1000);
    return d.toLocaleDateString(undefined, { weekday: 'long', month: 'short', day: 'numeric' });
  }

  function fmtTime(unix, dur) {
    const d = new Date(unix * 1000);
    const t = d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
    if (!dur) return t;
    const mins = Math.round(dur / 60);
    return t + ' (' + mins + 'm)';
  }

  function makeBadge(text, cls) {
    return el('span', 'badge' + (cls ? ' ' + cls : ''), text);
  }

  function makeTag(text) {
    return el('span', 'tag', text);
  }

  function makeChevron(isOpen) {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('viewBox', '0 0 16 16');
    svg.setAttribute('width', '14');
    svg.setAttribute('height', '14');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('class', 'chev' + (isOpen ? ' open' : ''));
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    path.setAttribute('d', 'M6 3.5L10.5 8 6 12.5');
    path.setAttribute('fill', 'none');
    path.setAttribute('stroke', 'currentColor');
    path.setAttribute('stroke-width', '1.8');
    path.setAttribute('stroke-linecap', 'round');
    path.setAttribute('stroke-linejoin', 'round');
    svg.appendChild(path);
    return svg;
  }

  function fmtEpCode(season, episode) {
    return 'S' + String(season || 0).padStart(2, '0') + 'E' + String(episode || 0).padStart(2, '0');
  }

  function confirmButton(label, confirmLabel, cls, onConfirm) {
    const btn = el('button', 'btn ' + (cls || ''), label);
    btn.type = 'button';
    let armed = false;
    let resetTimer = null;
    btn.addEventListener('click', function () {
      if (!armed) {
        armed = true;
        btn.textContent = confirmLabel;
        resetTimer = setTimeout(function () { armed = false; btn.textContent = label; }, 4000);
        return;
      }
      clearTimeout(resetTimer);
      armed = false;
      btn.disabled = true;
      btn.textContent = 'Working...';
      onConfirm().finally(function () {
        btn.disabled = false;
        btn.textContent = label;
      });
    });
    return btn;
  }

  function initDVR() {
    const statusLine = document.getElementById('status-line');
    const statsRow = document.getElementById('stats-row');
    const schedulePanel = document.getElementById('panel-schedule');
    const passesPanel = document.getElementById('panel-passes');
    const recordingsPanel = document.getElementById('panel-recordings');
    const opportunitiesPanel = document.getElementById('panel-opportunities');
    const requestsPanel = document.getElementById('panel-requests');
    const activityPanel = document.getElementById('panel-activity');
    const searchForm = document.getElementById('search-form');
    const searchInput = document.getElementById('search-input');
    const searchResults = document.getElementById('search-results');

    let oppPollTimer = null;
    let reqPollTimer = null;
    let oppFilter = { kind: 'all', media: 'all', source: 'all' };
    let reqFilter = { state: 'all', match: 'airing', media: 'all' };
    let lastOppData = null;
    let lastReqData = null;
    const expandedGroups = new Set();

    if (!boot.isOwner) {
      if (statusLine) statusLine.textContent = 'Channels DVR is only available to the server owner.';
      if (statsRow) statsRow.replaceChildren();
      const tabsEl = document.querySelector('.tabs');
      if (tabsEl) tabsEl.classList.add('hidden');
      document.querySelectorAll('.panel').forEach(function (p) { p.classList.add('hidden'); });
      return;
    }
    const reqExpanded = new Set();
    let fastTierOpen = false;
    let reqFastOpen = false;
    const oppTabCount = document.getElementById('opp-tab-count');
    const reqTabCount = document.getElementById('req-tab-count');

    function stopOppPoll() {
      if (oppPollTimer) {
        clearTimeout(oppPollTimer);
        oppPollTimer = null;
      }
    }

    function stopReqPoll() {
      if (reqPollTimer) {
        clearTimeout(reqPollTimer);
        reqPollTimer = null;
      }
    }

    document.querySelectorAll('.tab').forEach(function (tab) {
      tab.addEventListener('click', function () {
        const name = tab.dataset.tab;
        document.querySelectorAll('.tab').forEach(function (b) {
          const active = b.dataset.tab === name;
          b.classList.toggle('active', active);
          b.setAttribute('aria-selected', String(active));
        });
        schedulePanel.classList.toggle('hidden', name !== 'schedule');
        passesPanel.classList.toggle('hidden', name !== 'passes');
        recordingsPanel.classList.toggle('hidden', name !== 'recordings');
        opportunitiesPanel.classList.toggle('hidden', name !== 'opportunities');
        requestsPanel.classList.toggle('hidden', name !== 'requests');
        document.getElementById('panel-search').classList.toggle('hidden', name !== 'search');
        activityPanel.classList.toggle('hidden', name !== 'activity');
        stopOppPoll();
        stopReqPoll();
        if (name === 'recordings') loadRecordings();
        if (name === 'opportunities') loadOpportunities();
        if (name === 'requests') loadRequests();
        if (name === 'activity') loadActivity();
      });
    });

    function renderSchedule(data) {
      schedulePanel.replaceChildren();
      if (!data.jobs || data.jobs.length === 0) {
        schedulePanel.appendChild(el('div', 'empty', 'No upcoming recordings scheduled.'));
        return;
      }
      const groups = new Map();
      data.jobs.forEach(function (j) {
        const day = fmtDay(j.time);
        if (!groups.has(day)) groups.set(day, []);
        groups.get(day).push(j);
      });
      groups.forEach(function (items, day) {
        schedulePanel.appendChild(el('h2', '', day));
        const card = el('div', 'card');
        items.forEach(function (j) {
          const row = el('div', 'row');
          const main = el('div', 'row-main');
          const titleLine = el('div', 'row-title', j.event_title || j.name);
          const badges = el('span', 'badges');
          if (j.category && j.category !== 'other') badges.appendChild(makeTag(j.category.toUpperCase()));
          if (j.source_badge) badges.appendChild(makeTag(j.source_badge));
          if (j.skipped) badges.appendChild(makeBadge('SKIPPED', 'warn'));
          if (j.failed || j.dead) badges.appendChild(makeBadge('FAILED', 'rec'));
          titleLine.appendChild(badges);
          main.appendChild(titleLine);

          const subParts = [fmtTime(j.time, j.duration)];
          if (j.channel) subParts.push('Ch ' + j.channel);
          if (j.episode_title) subParts.push(j.episode_title);
          else if (j.event_title && j.name && j.event_title !== j.name) subParts.push(j.name);
          main.appendChild(el('div', 'row-sub', subParts.join(' · ')));
          row.appendChild(main);

          if (data.is_owner) {
            const actions = el('div', 'actions');
            actions.appendChild(confirmButton('Cancel', 'Confirm cancel', 'danger', function () {
              return act('delete_job', { id: j.id }).then(function (res) {
                if (res.ok) { toast('Cancelled recording', 'ok'); load(); }
                else toast(res.error || 'Could not cancel', 'error');
              });
            }));
            row.appendChild(actions);
          }
          card.appendChild(row);
        });
        schedulePanel.appendChild(card);
      });
    }

    function renderPasses(data) {
      passesPanel.replaceChildren();
      if (!data.rules || data.rules.length === 0) {
        passesPanel.appendChild(el('div', 'empty', 'No Series Passes or rules configured.'));
        return;
      }
      const card = el('div', 'card');
      data.rules.forEach(function (r) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        const titleLine = el('div', 'row-title', r.name);
        const badges = el('span', 'badges');
        badges.appendChild(makeTag(r.num_jobs + ' jobs'));
        if (r.paused) badges.appendChild(makeBadge('PAUSED', 'warn'));
        titleLine.appendChild(badges);
        main.appendChild(titleLine);
        const sub = ['Priority ' + r.priority];
        if (r.keep_num > 0) sub.push('Keep ' + r.keep_num);
        main.appendChild(el('div', 'row-sub', sub.join(' · ')));
        row.appendChild(main);

        if (data.is_owner) {
          const actions = el('div', 'actions');
          actions.appendChild(confirmButton('Delete', 'Confirm delete', 'danger', function () {
            return act('delete_rule', { id: r.id }).then(function (res) {
              if (res.ok) { toast('Deleted pass', 'ok'); load(); }
              else toast(res.error || 'Could not delete pass', 'error');
            });
          }));
          row.appendChild(actions);
        }
        card.appendChild(row);
      });
      passesPanel.appendChild(card);
    }

    function renderSearch(res) {
      searchResults.replaceChildren();
      if (!res.ok) {
        searchResults.appendChild(el('div', 'empty', res.error || 'Search failed'));
        return;
      }
      if (!res.airings || res.airings.length === 0) {
        searchResults.appendChild(el('div', 'empty', res.query ? 'No matching airings found.' : 'Type a movie, show, or sports event to search.'));
        return;
      }
      const card = el('div', 'card');
      res.airings.forEach(function (a) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        const titleLine = el('div', 'row-title', a.event_title || a.title);
        const badges = el('span', 'badges');
        if (a.scheduled) badges.appendChild(makeBadge('REC', 'rec'));
        if (a.category && a.category !== 'other') badges.appendChild(makeTag(a.category.toUpperCase()));
        if (a.quality_label) badges.appendChild(makeTag(a.quality_label));
        if (a.source_badge) badges.appendChild(makeTag(a.source_badge));
        titleLine.appendChild(badges);
        main.appendChild(titleLine);

        const sub = [fmtDay(a.time) + ', ' + fmtTime(a.time, a.duration), 'Ch ' + a.channel];
        if (a.episode_title) sub.push(a.episode_title);
        else if (a.event_title && a.title && a.event_title !== a.title) sub.push(a.title);
        main.appendChild(el('div', 'row-sub', sub.join(' · ')));
        row.appendChild(main);

        if (boot.isOwner && !a.scheduled) {
          const actions = el('div', 'actions');
          const recBtn = el('button', 'btn primary', 'Record');
          recBtn.type = 'button';
          recBtn.addEventListener('click', function () {
            recBtn.disabled = true;
            act('record_airing', { ref: a.ref }).then(function (r) {
              if (r.ok) { toast('Scheduled recording', 'ok'); load(); doSearch(); }
              else toast(r.error || 'Could not schedule', 'error');
            }).finally(function () { recBtn.disabled = false; });
          });
          actions.appendChild(recBtn);
          if (a.category === 'show' && a.series_id) {
            const passBtn = el('button', 'btn', 'Series Pass');
            passBtn.type = 'button';
            passBtn.addEventListener('click', function () {
              passBtn.disabled = true;
              act('create_pass', { series_id: a.series_id, name: a.title, all_eps: false }).then(function (r) {
                if (r.ok) { toast('Created Series Pass', 'ok'); load(); }
                else toast(r.error || 'Could not create pass', 'error');
              }).finally(function () { passBtn.disabled = false; });
            });
            actions.appendChild(passBtn);
          }
          row.appendChild(actions);
        }
        card.appendChild(row);
      });
      searchResults.appendChild(card);
    }

    function loadRecordings() {
      recordingsPanel.replaceChildren(el('div', 'empty', 'Loading recordings...'));
      rpc('recordings').then(renderRecordings).catch(function (err) {
        recordingsPanel.replaceChildren(el('div', 'empty', err.message));
      });
    }

    let recFilter = 'all';
    let lastRecData = null;
    const recComskipOpen = new Set();

    function fmtHMS(sec) {
      const s = Math.max(0, Math.round(sec || 0));
      const h = Math.floor(s / 3600);
      const m = Math.floor((s % 3600) / 60);
      const r = s % 60;
      if (h > 0) return h + ':' + String(m).padStart(2, '0') + ':' + String(r).padStart(2, '0');
      return m + ':' + String(r).padStart(2, '0');
    }

    function fmtDurShort(sec) {
      const s = Math.max(0, Math.round(sec || 0));
      const m = Math.floor(s / 60);
      const r = s % 60;
      if (m > 0 && r > 0) return m + 'm ' + r + 's';
      if (m > 0) return m + 'm';
      return r + 's';
    }

    function copyText(text, label) {
      const fallback = function () {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.setAttribute('readonly', '');
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        let ok = false;
        try { ok = document.execCommand('copy'); } catch (_) { ok = false; }
        ta.remove();
        toast(ok ? 'Copied ' + label : 'Copy blocked by browser', ok ? 'ok' : 'error');
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(function () {
          toast('Copied ' + label, 'ok');
        }).catch(fallback);
      } else {
        fallback();
      }
    }

    function renderRecordings(data) {
      lastRecData = data;
      recordingsPanel.replaceChildren();
      if (!data.folder_granted) {
        const warn = el('div', 'banner');
        warn.appendChild(el('div', 'row-title', 'DVR folder not granted yet'));
        warn.appendChild(el('div', 'row-sub', 'Open Add-ons → Channels DVR → Access and grant the read-only dvr folder (for example /data/pool/DVR) to enable importing recordings.'));
        recordingsPanel.appendChild(warn);
      }

      const allRecs = data.recordings || [];
      const importedCount = allRecs.filter(function (r) { return r.status === 'imported'; }).length;
      const watchedCount = allRecs.filter(function (r) { return r.watched_dvr || (r.watched_library && r.watched_library_exact); }).length;

      const summary = el('div', 'opp-summary');
      const meta = el('div', 'opp-summary-meta');
      meta.appendChild(el('span', '', allRecs.length + ' recordings · ' + importedCount + ' imported · ' + watchedCount + ' watched'));
      const cleanMode = data.auto_cleanup_mode || 'off';
      const cleanLabel = cleanMode === 'off' ? 'off' : cleanMode.replace(/_/g, ' ') + ' (' + (data.auto_cleanup_after_days || 7) + 'd)';
      meta.appendChild(makeBadge('Auto-cleanup: ' + cleanLabel, cleanMode !== 'off' ? 'info' : ''));
      meta.appendChild(makeBadge('Watch sync: ' + (data.sync_watched_to_dvr ? 'on' : 'off'), data.sync_watched_to_dvr ? 'info' : ''));
      if (data.webhook_configured) meta.appendChild(makeBadge('Webhook: on', 'info'));
      summary.appendChild(meta);
      recordingsPanel.appendChild(summary);

      const filters = el('div', 'filter-bar');
      const fGroup = el('div', 'filter-group');
      [['all', 'All'], ['action', 'Needs Action'], ['imported', 'Imported'], ['watched', 'Watched']].forEach(function (opt) {
        const b = el('button', 'pill' + (recFilter === opt[0] ? ' active' : ''), opt[1]);
        b.type = 'button';
        b.addEventListener('click', function () {
          recFilter = opt[0];
          if (lastRecData) renderRecordings(lastRecData);
        });
        fGroup.appendChild(b);
      });
      filters.appendChild(fGroup);
      recordingsPanel.appendChild(filters);

      const recs = allRecs.filter(function (r) {
        if (recFilter === 'imported') return r.status === 'imported';
        if (recFilter === 'watched') return !!(r.watched_dvr || (r.watched_library && r.watched_library_exact));
        if (recFilter === 'action') return r.status === 'ready' || r.status === 'needs_match' || r.status === 'failed' || r.status === 'corrupted';
        return true;
      });
      if (recs.length === 0) {
        recordingsPanel.appendChild(el('div', 'empty', allRecs.length === 0 ? 'No finished recordings found in Channels DVR yet.' : 'No recordings match this filter.'));
        return;
      }
      const statusLabels = {
        waiting_comskip: ['Waiting Comskip', 'warn'],
        recording: ['Recording', 'warn'],
        ready: ['Ready to import', 'good'],
        needs_match: ['Needs match', 'warn'],
        imported: ['Imported', 'good'],
        skipped_existing: ['Already in Library', ''],
        skipped_sports: ['Sports (untouched)', ''],
        corrupted: ['Corrupted / partial (skipped)', 'rec'],
        dismissed: ['Dismissed', ''],
        failed: ['Failed', 'rec']
      };
      const card = el('div', 'card');
      recs.forEach(function (rec) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        const tl = el('div', 'row-title', rec.title);
        const badges = el('span', 'badges');
        const stMeta = statusLabels[rec.status] || [rec.status, ''];
        badges.appendChild(makeBadge(stMeta[0], stMeta[1]));
        if (rec.watched_dvr) badges.appendChild(makeBadge('Watched (DVR)', 'good'));
        if (rec.watched_library && rec.watched_library_exact) badges.appendChild(makeBadge('Watched (Library)', 'info'));
        else if (rec.watched_library) badges.appendChild(makeTag('Show watched'));
        if (rec.favorited) badges.appendChild(makeTag('Favorited'));
        if (rec.cleanup_eligible) badges.appendChild(makeBadge('Cleanup ready', 'warn'));
        if (rec.quality_label) badges.appendChild(makeTag(rec.quality_label));
        if (rec.source_badge) badges.appendChild(makeTag(rec.source_badge));
        const hasSegs = rec.commercials && rec.commercials.length > 0;
        if (hasSegs) {
          badges.appendChild(makeBadge('Comskip ' + rec.commercials.length + ' breaks (' + fmtDurShort(rec.commercial_total_sec) + ')', 'good'));
        } else if (rec.processed || rec.commercial_detect_source) {
          badges.appendChild(makeBadge('Comskip 0 breaks', 'good'));
        }
        tl.appendChild(badges);
        main.appendChild(tl);
        const sub = [];
        if (rec.season || rec.episode) sub.push('S' + rec.season + 'E' + rec.episode);
        if (rec.episode_title) sub.push(rec.episode_title);
        if (rec.match_name) sub.push('Match: ' + rec.match_name);
        if (rec.target) sub.push('→ ' + rec.target);
        if (rec.error) sub.push(rec.error);
        main.appendChild(el('div', 'row-sub', sub.join(' · ') || rec.path));
        row.appendChild(main);

        if (data.is_owner && rec.completed) {
          const actions = el('div', 'actions');
          if (data.folder_granted && rec.status !== 'imported' && rec.status !== 'skipped_sports' && rec.status !== 'corrupted') {
            if (rec.status === 'ready' || rec.status === 'failed') {
              const impBtn = el('button', 'btn primary', 'Import');
              impBtn.type = 'button';
              impBtn.addEventListener('click', function () {
                impBtn.disabled = true;
                act('import_recording', { file_id: rec.file_id, title_id: rec.match_title_id || 0, season: rec.season || 0, episode: rec.episode || 0, replace: false }).then(function (r) {
                  if (r.ok) { toast(r.message || 'Imported', 'ok'); loadRecordings(); }
                  else toast(r.error || 'Import failed', 'error');
                }).finally(function () { impBtn.disabled = false; });
              });
              actions.appendChild(impBtn);
            }
            if (rec.status === 'skipped_existing') {
              actions.appendChild(confirmButton('Import & Replace', 'Confirm replace', 'danger', function () {
                return act('import_recording', { file_id: rec.file_id, title_id: rec.match_title_id || 0, season: rec.season || 0, episode: rec.episode || 0, replace: true }).then(function (r) {
                  if (r.ok) { toast(r.message || 'Replaced', 'ok'); loadRecordings(); }
                  else toast(r.error || 'Replace failed', 'error');
                });
              }));
            }
            if (rec.status === 'needs_match') {
              const matchBtn = el('button', 'btn', 'Pick Title');
              matchBtn.type = 'button';
              matchBtn.addEventListener('click', function () {
                const existing = row.querySelector('.picker');
                if (existing) { existing.remove(); return; }
                const picker = el('div', 'picker');
                picker.style.width = '100%';
                picker.style.marginTop = '8px';
                const form = el('form', 'search-bar');
                const inp = el('input');
                inp.type = 'search';
                inp.value = rec.title;
                const go = el('button', 'btn primary', 'Find');
                go.type = 'submit';
                form.appendChild(inp);
                form.appendChild(go);
                const results = el('div');
                picker.appendChild(form);
                picker.appendChild(results);
                row.appendChild(picker);
                form.addEventListener('submit', function (ev) {
                  ev.preventDefault();
                  rpc('libsearch/' + encodeB64URL({ q: inp.value })).then(function (lr) {
                    results.replaceChildren();
                    (lr.titles || []).forEach(function (t) {
                      const b = el('button', 'btn', t.name + (t.year ? ' (' + t.year + ')' : '') + ' [' + t.kind + ']');
                      b.type = 'button';
                      b.style.marginRight = '6px';
                      b.style.marginBottom = '6px';
                      b.addEventListener('click', function () {
                        act('import_recording', { file_id: rec.file_id, title_id: t.id, season: rec.season || 0, episode: rec.episode || 0, replace: false }).then(function (r) {
                          if (r.ok) { toast(r.message || 'Imported', 'ok'); loadRecordings(); }
                          else toast(r.error || 'Import failed', 'error');
                        });
                      });
                      results.appendChild(b);
                    });
                  });
                });
              });
              actions.appendChild(matchBtn);
            }
            if (rec.status !== 'dismissed') {
              const disBtn = el('button', 'btn', 'Dismiss');
              disBtn.type = 'button';
              disBtn.addEventListener('click', function () {
                act('dismiss_recording', { file_id: rec.file_id }).then(function () { loadRecordings(); });
              });
              actions.appendChild(disBtn);
            }
          }

          const watchBtn = el('button', 'btn', rec.watched_dvr ? 'Mark Unwatched' : 'Mark Watched');
          watchBtn.type = 'button';
          watchBtn.addEventListener('click', function () {
            watchBtn.disabled = true;
            act('mark_watched_dvr', { file_id: rec.file_id, watched: !rec.watched_dvr }).then(function (r) {
              if (r.ok) { toast(r.message || 'Updated', 'ok'); loadRecordings(); }
              else toast(r.error || 'Could not update watched state', 'error');
            }).finally(function () { watchBtn.disabled = false; });
          });
          actions.appendChild(watchBtn);

          if (hasSegs) {
            const comBtn = el('button', 'btn', recComskipOpen.has(rec.file_id) ? 'Hide Commercials' : 'Commercials');
            comBtn.type = 'button';
            comBtn.addEventListener('click', function () {
              if (recComskipOpen.has(rec.file_id)) recComskipOpen.delete(rec.file_id);
              else recComskipOpen.add(rec.file_id);
              if (lastRecData) renderRecordings(lastRecData);
            });
            actions.appendChild(comBtn);
          }

          if (rec.status !== 'corrupted') {
            const redetBtn = el('button', 'btn', 'Re-run Comskip');
            redetBtn.type = 'button';
            redetBtn.addEventListener('click', function () {
              redetBtn.disabled = true;
              act('redetect_comskip', { file_id: rec.file_id }).then(function (r) {
                if (r.ok) { toast(r.message || 'Queued commercial detection', 'ok'); loadRecordings(); }
                else toast(r.error || 'Could not start Comskip', 'error');
              }).finally(function () { redetBtn.disabled = false; });
            });
            actions.appendChild(redetBtn);
          }

          if (data.webhook_configured && rec.status === 'imported') {
            const hookBtn = el('button', 'btn', 'Send Webhook');
            hookBtn.type = 'button';
            hookBtn.addEventListener('click', function () {
              hookBtn.disabled = true;
              act('send_import_webhook', { file_id: rec.file_id }).then(function (r) {
                if (r.ok) toast(r.message || 'Sent webhook', 'ok');
                else toast(r.error || 'Webhook failed', 'error');
              }).finally(function () { hookBtn.disabled = false; });
            });
            actions.appendChild(hookBtn);
          }

          actions.appendChild(confirmButton('Remove from DVR', 'Confirm trash', 'danger', function () {
            return act('delete_recording', { file_id: rec.file_id }).then(function (r) {
              if (r.ok) { toast(r.message || 'Moved to trash', 'ok'); loadRecordings(); }
              else toast(r.error || 'Could not remove recording', 'error');
            });
          }));

          row.appendChild(actions);
        }
        card.appendChild(row);
        if (hasSegs && recComskipOpen.has(rec.file_id)) {
          const drawer = el('div', 'comskip-drawer');
          const dHead = el('div', 'row-sub', rec.commercials.length + ' commercial breaks · ' + fmtDurShort(rec.commercial_total_sec) + ' total' + (rec.commercial_detect_source ? ' · source: ' + rec.commercial_detect_source : ''));
          drawer.appendChild(dHead);
          const list = el('div', 'comskip-list');
          rec.commercials.forEach(function (seg, idx) {
            list.appendChild(makeTag('#' + (idx + 1) + ' ' + fmtHMS(seg.start) + '–' + fmtHMS(seg.end) + ' (' + fmtDurShort(seg.end - seg.start) + ')'));
          });
          drawer.appendChild(list);

          const btnRow = el('div', 'actions');
          const pre = el('pre', 'code-box', rec.edl || '');
          const edlTab = el('button', 'btn', 'Preview .edl');
          edlTab.type = 'button';
          edlTab.addEventListener('click', function () { pre.textContent = rec.edl || ''; });
          const ffTab = el('button', 'btn', 'Preview .ffmeta');
          ffTab.type = 'button';
          ffTab.addEventListener('click', function () { pre.textContent = rec.ffmeta || ''; });
          const copyEdl = el('button', 'btn primary', 'Copy .edl');
          copyEdl.type = 'button';
          copyEdl.addEventListener('click', function () { copyText(rec.edl || '', '.edl'); });
          const copyFF = el('button', 'btn', 'Copy .ffmeta');
          copyFF.type = 'button';
          copyFF.addEventListener('click', function () { copyText(rec.ffmeta || '', '.ffmeta'); });
          btnRow.appendChild(edlTab);
          btnRow.appendChild(ffTab);
          btnRow.appendChild(copyEdl);
          btnRow.appendChild(copyFF);
          drawer.appendChild(btnRow);
          drawer.appendChild(pre);
          card.appendChild(drawer);
        }
      });
      recordingsPanel.appendChild(card);
    }

    let actFilter = 'all';
    let lastActData = null;

    function loadActivity() {
      activityPanel.replaceChildren(el('div', 'empty', 'Loading activity...'));
      rpc('activity').then(renderActivity).catch(function (err) {
        activityPanel.replaceChildren(el('div', 'empty', err.message));
      });
    }

    function renderActivity(data) {
      lastActData = data;
      activityPanel.replaceChildren();
      const filters = el('div', 'filters');
      const fGroup = el('div', 'pill-group');
      [['all', 'All'], ['warn', 'Warnings & Errors']].forEach(function (opt) {
        const b = el('button', 'pill' + (actFilter === opt[0] ? ' active' : ''), opt[1]);
        b.type = 'button';
        b.addEventListener('click', function () {
          actFilter = opt[0];
          if (lastActData) renderActivity(lastActData);
        });
        fGroup.appendChild(b);
      });
      filters.appendChild(fGroup);
      const refBtn = el('button', 'btn', 'Refresh');
      refBtn.type = 'button';
      refBtn.addEventListener('click', loadActivity);
      filters.appendChild(refBtn);
      activityPanel.appendChild(filters);

      const all = (data && data.entries) || [];
      const entries = all.filter(function (e) {
        if (actFilter === 'warn') return e.level === 'WARN' || e.level === 'ERROR';
        return true;
      });
      if (entries.length === 0) {
        activityPanel.appendChild(el('div', 'empty', all.length === 0 ? 'No activity recorded yet.' : 'No warnings or errors recorded.'));
        return;
      }
      const card = el('div', 'card');
      entries.forEach(function (e) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        const tl = el('div', 'row-title', e.message);
        const badges = el('span', 'badges');
        const lvlCls = e.level === 'ERROR' ? 'rec' : (e.level === 'WARN' ? 'warn' : 'info');
        badges.appendChild(makeBadge(e.level, lvlCls));
        tl.appendChild(badges);
        main.appendChild(tl);
        const sub = [];
        if (e.time) sub.push(fmtTime(e.time));
        if (e.details) sub.push(e.details);
        main.appendChild(el('div', 'row-sub', sub.join(' · ')));
        row.appendChild(main);
        card.appendChild(row);
      });
      activityPanel.appendChild(card);
    }

    function loadOpportunities() {
      rpc('opportunities').then(function (data) {
        lastOppData = data;
        updateOppTabCount(data);
        renderOpportunities(data);
        stopOppPoll();
        if (data.running && !opportunitiesPanel.classList.contains('hidden')) {
          oppPollTimer = setTimeout(loadOpportunities, 2000);
        }
      }).catch(function (err) {
        opportunitiesPanel.replaceChildren(el('div', 'empty', err.message));
      });
    }

    function updateOppTabCount(data) {
      if (!oppTabCount) return;
      const total = (data.missing_count || 0) + (data.upgrade_count || 0);
      if (total > 0) {
        oppTabCount.textContent = String(total);
        oppTabCount.classList.remove('hidden');
      } else {
        oppTabCount.classList.add('hidden');
      }
    }

    function renderFilterPills(groupKey, options) {
      const wrap = el('div', 'filter-group');
      options.forEach(function (opt) {
        const b = el('button', 'pill' + (oppFilter[groupKey] === opt[0] ? ' active' : ''), opt[1]);
        b.type = 'button';
        b.addEventListener('click', function () {
          oppFilter[groupKey] = opt[0];
          if (lastOppData) renderOpportunities(lastOppData);
        });
        wrap.appendChild(b);
      });
      return wrap;
    }

    function groupByTitle(items) {
      const map = new Map();
      items.forEach(function (o) {
        const gk = o.media_kind + ':' + o.title_id;
        if (!map.has(gk)) {
          map.set(gk, {
            key: gk,
            title_id: o.title_id,
            title_name: o.title_name,
            media_kind: o.media_kind,
            year: o.year || 0,
            kind: o.kind,
            is_fast: !!o.is_fast,
            items: []
          });
        }
        map.get(gk).items.push(o);
      });
      const groups = Array.from(map.values());
      groups.forEach(function (g) {
        g.items.sort(function (a, b) {
          if (a.season !== b.season) return (a.season || 0) - (b.season || 0);
          if (a.episode !== b.episode) return (a.episode || 0) - (b.episode || 0);
          return (a.time || 0) - (b.time || 0);
        });
        g.bestRes = g.items.reduce(function (m, x) { return Math.max(m, x.broadcast_res || 0); }, 0);
        g.nextItem = g.items.find(function (x) { return !x.scheduled; }) || g.items[0];
        g.earliestTime = g.items.reduce(function (m, x) { return Math.min(m, x.time || Infinity); }, Infinity);
        g.scheduledCount = g.items.filter(function (x) { return !!x.scheduled; }).length;
      });
      groups.sort(function (a, b) {
        if (a.media_kind !== b.media_kind) return a.media_kind === 'movie' ? -1 : 1;
        if (a.earliestTime !== b.earliestTime) return a.earliestTime - b.earliestTime;
        return a.title_name.localeCompare(b.title_name);
      });
      return groups;
    }

    function seasonSpanLabel(items) {
      const seasons = [];
      items.forEach(function (x) {
        if (x.season > 0 && seasons.indexOf(x.season) < 0) seasons.push(x.season);
      });
      seasons.sort(function (a, b) { return a - b; });
      if (seasons.length === 0) return '';
      if (seasons.length === 1) return 'S' + String(seasons[0]).padStart(2, '0');
      return 'S' + String(seasons[0]).padStart(2, '0') + '–S' + String(seasons[seasons.length - 1]).padStart(2, '0');
    }

    function recordOppAction(o, btn) {
      btn.disabled = true;
      return act('record_opportunity', {
        ref: o.airing_ref,
        key: o.key,
        title_id: o.title_id,
        slot_id: o.slot_id || 0,
        season: o.season || 0,
        episode: o.episode || 0,
        is_upgrade: o.kind === 'upgrade'
      }).then(function (r) {
        if (r.ok) { toast(r.message || 'Scheduled recording', 'ok'); load(); loadOpportunities(); }
        else toast(r.error || 'Could not schedule', 'error');
      }).finally(function () { btn.disabled = false; });
    }

    function renderSingleOppRow(o, isOwner) {
      const row = el('div', 'row');
      const main = el('div', 'row-main');
      let heading = o.title_name;
      if (o.media_kind === 'movie' && o.year) heading += ' (' + o.year + ')';
      else if (o.season || o.episode) heading += ' ' + fmtEpCode(o.season, o.episode);
      const tl = el('div', 'row-title', heading);
      const badges = el('span', 'badges');
      badges.appendChild(makeBadge(o.kind === 'upgrade' ? 'Upgrade' : 'Missing', o.kind === 'upgrade' ? 'good' : 'warn'));
      if (o.scheduled) badges.appendChild(makeBadge(o.auto_scheduled ? 'Auto Rec' : 'Rec', 'rec'));
      if (o.kind === 'upgrade' && o.current_quality) badges.appendChild(makeTag(o.current_quality + ' → ' + o.broadcast_label));
      else if (o.broadcast_label) badges.appendChild(makeTag(o.broadcast_label));
      if (o.source_badge) badges.appendChild(makeTag(o.source_badge));
      if (!o.high_confidence) badges.appendChild(makeBadge('Check year', 'warn'));
      tl.appendChild(badges);
      main.appendChild(tl);

      const sub = [fmtDay(o.time) + ', ' + fmtTime(o.time, o.duration), 'Ch ' + o.channel];
      if (o.episode_title) sub.push(o.episode_title);
      main.appendChild(el('div', 'row-sub', sub.join(' · ')));
      row.appendChild(main);

      if (isOwner && !o.scheduled) {
        const actions = el('div', 'actions');
        const recBtn = el('button', 'btn primary', o.kind === 'upgrade' ? 'Record Upgrade' : 'Record');
        recBtn.type = 'button';
        recBtn.addEventListener('click', function () { recordOppAction(o, recBtn); });
        actions.appendChild(recBtn);

        const disBtn = el('button', 'btn', 'Dismiss');
        disBtn.type = 'button';
        disBtn.addEventListener('click', function () {
          act('dismiss_opportunity', { key: o.key }).then(function () { loadOpportunities(); });
        });
        actions.appendChild(disBtn);
        row.appendChild(actions);
      }
      return row;
    }

    function renderOppTier(tierId, title, items, isOwner, collapsible, isOpen, onToggle) {
      if (items.length === 0) return null;
      const groups = groupByTitle(items);
      const section = el('section', 'tier');
      const head = el('div', 'tier-head');
      const countText = items.length + (items.length === 1 ? ' item' : ' items') + ' · ' + groups.length + (groups.length === 1 ? ' title' : ' titles');

      if (collapsible) {
        const btn = el('button', 'tier-toggle');
        btn.type = 'button';
        btn.setAttribute('aria-expanded', String(isOpen));
        btn.appendChild(makeChevron(isOpen));
        btn.appendChild(el('span', 'tier-title', title));
        btn.appendChild(el('span', 'tier-meta', countText));
        btn.addEventListener('click', onToggle);
        head.appendChild(btn);
      } else {
        head.appendChild(el('span', 'tier-title', title));
        head.appendChild(el('span', 'tier-meta', countText));
      }
      section.appendChild(head);

      if (collapsible && !isOpen) return section;

      const card = el('div', 'card');
      groups.forEach(function (g) {
        if (g.items.length === 1) {
          card.appendChild(renderSingleOppRow(g.items[0], isOwner));
          return;
        }
        const gKey = tierId + ':' + g.key;
        const open = expandedGroups.has(gKey);
        const wrap = el('div', 'group');
        const gHead = el('div', 'group-head');
        gHead.setAttribute('role', 'button');
        gHead.setAttribute('tabindex', '0');
        gHead.setAttribute('aria-expanded', String(open));

        const lead = el('div', 'group-lead');
        lead.appendChild(makeChevron(open));
        const info = el('div', 'row-main');
        const tl = el('div', 'row-title', g.title_name);
        const badges = el('span', 'badges');
        badges.appendChild(el('span', 'count-pill', g.items.length + ' eps'));
        const span = seasonSpanLabel(g.items);
        if (span) badges.appendChild(makeTag(span));
        if (g.nextItem.broadcast_label) badges.appendChild(makeTag(g.nextItem.broadcast_label));
        const srcs = [];
        g.items.forEach(function (x) {
          if (x.source_badge && srcs.indexOf(x.source_badge) < 0) srcs.push(x.source_badge);
        });
        srcs.slice(0, 2).forEach(function (s) { badges.appendChild(makeTag(s)); });
        if (g.scheduledCount > 0) badges.appendChild(makeBadge(g.scheduledCount + ' Rec', 'rec'));
        tl.appendChild(badges);
        info.appendChild(tl);

        const next = g.nextItem;
        const sub = ['Next: ' + fmtEpCode(next.season, next.episode) + ' · ' + fmtDay(next.time) + ', ' + fmtTime(next.time, next.duration), 'Ch ' + next.channel];
        info.appendChild(el('div', 'row-sub', sub.join(' · ')));
        lead.appendChild(info);
        gHead.appendChild(lead);

        if (isOwner) {
          const actions = el('div', 'actions');
          if (!next.scheduled) {
            const recNext = el('button', 'btn primary sm', 'Record Next');
            recNext.type = 'button';
            recNext.addEventListener('click', function (ev) {
              ev.stopPropagation();
              recordOppAction(next, recNext);
            });
            actions.appendChild(recNext);
          }
          const disGrp = confirmButton('Dismiss Show', 'Confirm dismiss', 'danger sm', function () {
            return act('dismiss_group', { title_id: g.title_id, kind: g.kind, is_fast: g.is_fast }).then(function (r) {
              if (r.ok) { toast(r.message || 'Dismissed show', 'ok'); loadOpportunities(); }
              else toast(r.error || 'Could not dismiss', 'error');
            });
          });
          disGrp.addEventListener('click', function (ev) { ev.stopPropagation(); });
          actions.appendChild(disGrp);
          gHead.appendChild(actions);
        }

        const toggle = function () {
          if (expandedGroups.has(gKey)) expandedGroups.delete(gKey);
          else expandedGroups.add(gKey);
          if (lastOppData) renderOpportunities(lastOppData);
        };
        gHead.addEventListener('click', toggle);
        gHead.addEventListener('keydown', function (ev) {
          if (ev.key === 'Enter' || ev.key === ' ') {
            ev.preventDefault();
            toggle();
          }
        });
        wrap.appendChild(gHead);

        if (open) {
          const list = el('div', 'ep-list');
          g.items.forEach(function (ep) {
            const er = el('div', 'ep-row');
            const em = el('div', 'ep-main');
            em.appendChild(el('span', 'ep-code', fmtEpCode(ep.season, ep.episode)));
            if (ep.episode_title) em.appendChild(el('span', 'ep-name', ep.episode_title));
            em.appendChild(el('span', 'ep-meta', fmtDay(ep.time) + ', ' + fmtTime(ep.time, ep.duration) + ' · Ch ' + ep.channel));
            if (ep.source_badge && srcs.length > 1) em.appendChild(makeTag(ep.source_badge));
            if (ep.scheduled) em.appendChild(makeBadge(ep.auto_scheduled ? 'Auto Rec' : 'Rec', 'rec'));
            er.appendChild(em);

            if (isOwner && !ep.scheduled) {
              const ea = el('div', 'actions');
              const rb = el('button', 'btn primary sm', ep.kind === 'upgrade' ? 'Upgrade' : 'Record');
              rb.type = 'button';
              rb.addEventListener('click', function () { recordOppAction(ep, rb); });
              ea.appendChild(rb);
              const db = el('button', 'btn sm', 'Dismiss');
              db.type = 'button';
              db.addEventListener('click', function () {
                act('dismiss_opportunity', { key: ep.key }).then(function () { loadOpportunities(); });
              });
              ea.appendChild(db);
              er.appendChild(ea);
            }
            list.appendChild(er);
          });
          wrap.appendChild(list);
        }
        card.appendChild(wrap);
      });
      section.appendChild(card);
      return section;
    }

    function renderOpportunities(data) {
      opportunitiesPanel.replaceChildren();

      const summary = el('div', 'opp-summary');
      const meta = el('div', 'opp-summary-meta');
      const modeLabel = (data.auto_record_mode || 'off').replace(/_/g, ' ');
      if (data.running) {
        meta.appendChild(el('span', '', 'Scanning library against Channels DVR guide...'));
      } else if (data.scanned_at) {
        const when = new Date(data.scanned_at * 1000).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
        meta.appendChild(el('span', '', 'Scanned ' + when + ' (' + ((data.duration_ms || 0) / 1000).toFixed(1) + 's)'));
        meta.appendChild(el('span', '', '· ' + (data.missing_count || 0) + ' missing · ' + (data.upgrade_count || 0) + ' upgrades'));
        meta.appendChild(makeBadge('Auto-record: ' + modeLabel, data.auto_record_mode && data.auto_record_mode !== 'off' ? 'info' : ''));
      } else {
        meta.appendChild(el('span', '', 'No scan run yet'));
        meta.appendChild(makeBadge('Auto-record: ' + modeLabel, ''));
      }
      summary.appendChild(meta);

      if (data.is_owner) {
        const scanBtn = el('button', 'btn primary', data.running ? 'Scanning...' : 'Scan Now');
        scanBtn.type = 'button';
        scanBtn.disabled = !!data.running;
        scanBtn.addEventListener('click', function () {
          scanBtn.disabled = true;
          act('scan_opportunities', {}).then(function (r) {
            if (r.ok) { toast(r.message || 'Scan started', 'ok'); loadOpportunities(); }
            else toast(r.error || 'Could not start scan', 'error');
          });
        });
        summary.appendChild(scanBtn);
      }
      opportunitiesPanel.appendChild(summary);

      if (data.error) {
        const errBox = el('div', 'banner');
        errBox.appendChild(el('div', 'row-title', 'Scan error'));
        errBox.appendChild(el('div', 'row-sub', data.error));
        opportunitiesPanel.appendChild(errBox);
      }

      const filters = el('div', 'filter-bar');
      filters.appendChild(renderFilterPills('kind', [['all', 'All'], ['missing', 'Missing'], ['upgrade', 'Upgrades']]));
      filters.appendChild(renderFilterPills('media', [['all', 'All Media'], ['movie', 'Movies'], ['show', 'TV']]));
      filters.appendChild(renderFilterPills('source', [['all', 'All Sources'], ['nonfast', 'Broadcast & Cable'], ['fast', 'FAST']]));
      opportunitiesPanel.appendChild(filters);

      const items = (data.opportunities || []).filter(function (o) {
        if (o.dismissed) return false;
        if (oppFilter.kind !== 'all' && o.kind !== oppFilter.kind) return false;
        if (oppFilter.media !== 'all' && o.media_kind !== oppFilter.media) return false;
        if (oppFilter.source === 'fast' && !o.is_fast) return false;
        if (oppFilter.source === 'nonfast' && o.is_fast) return false;
        return true;
      });

      if (items.length === 0) {
        opportunitiesPanel.appendChild(el('div', 'empty', data.running ? 'Scanning guide data...' : 'No matching opportunities found in the next ' + (data.window_hours || 48) + ' hours.'));
        return;
      }

      const upgrades = items.filter(function (o) { return o.kind === 'upgrade'; });
      const missingDirect = items.filter(function (o) { return o.kind === 'missing' && !o.is_fast; });
      const missingFast = items.filter(function (o) { return o.kind === 'missing' && o.is_fast; });

      const t1 = renderOppTier('upgrades', 'Quality Upgrades', upgrades, data.is_owner, false, true, null);
      if (t1) opportunitiesPanel.appendChild(t1);
      const t2 = renderOppTier('missing-direct', 'Missing · Broadcast & Cable', missingDirect, data.is_owner, false, true, null);
      if (t2) opportunitiesPanel.appendChild(t2);
      const showFastOpen = fastTierOpen || oppFilter.source === 'fast';
      const t3 = renderOppTier('missing-fast', 'Missing · FAST Channels (Pluto / Samsung)', missingFast, data.is_owner, oppFilter.source !== 'fast', showFastOpen, function () {
        fastTierOpen = !fastTierOpen;
        renderOpportunities(data);
      });
      if (t3) opportunitiesPanel.appendChild(t3);
    }

    function doSearch() {
      const q = (searchInput.value || '').trim();
      if (!q) return;
      searchResults.replaceChildren(el('div', 'empty', 'Searching guide...'));
      rpc('search/' + encodeB64URL({ q: q })).then(renderSearch).catch(function (err) {
        searchResults.replaceChildren(el('div', 'empty', err.message));
      });
    }

    searchForm.addEventListener('submit', function (e) {
      e.preventDefault();
      doSearch();
    });

    function load() {
      rpc('dashboard').then(function (data) {
        statsRow.replaceChildren();
        if (!data.connected) {
          statusLine.textContent = 'Offline: ' + (data.error || 'cannot reach ' + data.channels_url);
          schedulePanel.replaceChildren(el('div', 'empty', 'Channels DVR is unreachable. Check your Channels DVR URL and make sure its host:port is listed under Also allow your own server.'));
          return;
        }
        statusLine.textContent = 'Connected to ' + data.channels_url + (data.version ? ' (v' + data.version + ')' : '') + (data.is_owner ? '' : ' · read-only');
        if (data.stats) {
          statsRow.appendChild(el('span', 'stat', data.stats.jobs + ' scheduled'));
          statsRow.appendChild(el('span', 'stat', data.stats.rules + ' passes'));
          statsRow.appendChild(el('span', 'stat', data.stats.lineups + ' lineups'));
        }
        renderSchedule(data);
        renderPasses(data);
      }).catch(function (err) {
        statusLine.textContent = 'Error: ' + err.message;
      });
    }

    load();
    rpc('opportunities').then(function (data) {
      lastOppData = data;
      updateOppTabCount(data);
    }).catch(function () {});
    rpc('requests').then(function (data) {
      lastReqData = data;
      updateReqTabCount(data);
    }).catch(function () {});

    function updateReqTabCount(data) {
      if (!reqTabCount) return;
      const n = (data && data.airing_soon_count) || 0;
      if (n > 0) {
        reqTabCount.textContent = String(n);
        reqTabCount.classList.remove('hidden');
      } else {
        reqTabCount.classList.add('hidden');
      }
    }

    function loadRequests() {
      stopReqPoll();
      rpc('requests').then(function (data) {
        lastReqData = data;
        updateReqTabCount(data);
        renderRequests(data);
        if (data.running) {
          reqPollTimer = setTimeout(loadRequests, 1500);
        }
      }).catch(function (err) {
        requestsPanel.replaceChildren(el('div', 'empty', 'Error loading requests: ' + err.message));
      });
    }

    function makeReqFilterPills(group, options) {
      const wrap = el('div', 'filter-group');
      options.forEach(function (opt) {
        const b = el('button', 'pill' + (reqFilter[group] === opt[0] ? ' active' : ''), opt[1]);
        b.type = 'button';
        b.addEventListener('click', function () {
          reqFilter[group] = opt[0];
          if (lastReqData) renderRequests(lastReqData);
        });
        wrap.appendChild(b);
      });
      return wrap;
    }

    function recordReqAction(askId, ref, btn) {
      btn.disabled = true;
      return act('record_request', { ask_id: askId, ref: ref }).then(function (r) {
        if (r.ok) { toast(r.message || 'Scheduled recording', 'ok'); load(); loadRequests(); }
        else toast(r.error || 'Could not schedule', 'error');
      }).finally(function () { btn.disabled = false; });
    }

    function approveAndRecordAction(req, airing, btn) {
      const askId = Number(req.ask_id);
      if (!Number.isInteger(askId) || askId <= 0) {
        toast('Invalid request ID', 'error');
        return Promise.resolve();
      }
      btn.disabled = true;
      return bridgeAPI('POST', '/api/v1/asks/' + askId + '/approve', {}).then(function (res) {
        if (res.status < 200 || res.status >= 300) {
          const msg = (res.body && res.body.error) || ('Approval failed (HTTP ' + res.status + ')');
          toast(msg, 'error');
          return null;
        }
        return act('record_request', { ask_id: askId, ref: airing.ref }).then(function (r) {
          if (r.ok) toast('Approved and scheduled recording', 'ok');
          else toast('Approved, but scheduling failed: ' + (r.error || 'unknown error'), 'error');
          load();
          loadRequests();
        });
      }).catch(function (err) {
        toast(err.message || 'Could not approve request', 'error');
      }).finally(function () { btn.disabled = false; });
    }

    function renderReqAiringRow(req, a, isOwner) {
      const row = el('div', 'row child-row');
      const main = el('div', 'row-main');
      const label = (a.season_number || a.episode_number)
        ? fmtEpCode(a.season_number, a.episode_number) + (a.episode_title ? ' · ' + a.episode_title : '')
        : (a.episode_title || a.title);
      const tl = el('div', 'row-title', label);
      const badges = el('span', 'badges');
      if (a.scheduled) badges.appendChild(makeBadge(a.auto_scheduled ? 'Auto Rec' : 'Rec', 'rec'));
      if (a.quality_label) badges.appendChild(makeTag(a.quality_label));
      if (a.source_badge) badges.appendChild(makeTag(a.source_badge));
      if (a.confidence === 'ambiguous') badges.appendChild(makeBadge('Check match', 'warn'));
      tl.appendChild(badges);
      main.appendChild(tl);
      const sub = [fmtDay(a.time) + ', ' + fmtTime(a.time, a.duration), 'Ch ' + a.channel];
      if (a.reason) sub.push(a.reason);
      main.appendChild(el('div', 'row-sub', sub.join(' · ')));
      row.appendChild(main);

      if (isOwner && !a.scheduled) {
        const actions = el('div', 'actions');
        if (req.state === 'asked') {
          const ab = el('button', 'btn primary', 'Approve & Record');
          ab.type = 'button';
          ab.addEventListener('click', function () { approveAndRecordAction(req, a, ab); });
          actions.appendChild(ab);
        } else {
          const rb = el('button', 'btn primary', 'Record');
          rb.type = 'button';
          rb.addEventListener('click', function () { recordReqAction(req.ask_id, a.ref, rb); });
          actions.appendChild(rb);
        }
        row.appendChild(actions);
      }
      return row;
    }

    function renderReqCard(req, isOwner) {
      const card = el('div', 'card');
      const hasAirings = req.airings && req.airings.length > 0;
      const canExpand = hasAirings && req.airings.length > 1;
      const isOpen = canExpand && reqExpanded.has(req.ask_id);
      const best = hasAirings ? (req.airings.find(function (x) { return !x.scheduled; }) || req.airings[0]) : null;

      const row = el('div', 'row' + (canExpand ? ' group-row' : ''));
      const main = el('div', 'row-main');
      let heading = req.name;
      if (req.kind === 'movie' && req.year) heading += ' (' + req.year + ')';
      const tl = el('div', 'row-title');
      if (canExpand) {
        const toggle = el('button', 'group-toggle');
        toggle.type = 'button';
        toggle.setAttribute('aria-expanded', String(isOpen));
        toggle.appendChild(makeChevron(isOpen));
        toggle.appendChild(el('span', '', heading));
        toggle.addEventListener('click', function () {
          if (reqExpanded.has(req.ask_id)) reqExpanded.delete(req.ask_id);
          else reqExpanded.add(req.ask_id);
          if (lastReqData) renderRequests(lastReqData);
        });
        tl.appendChild(toggle);
      } else {
        tl.appendChild(el('span', '', heading));
      }

      const badges = el('span', 'badges');
      badges.appendChild(makeBadge(req.state === 'asked' ? 'Waiting' : 'Approved', req.state === 'asked' ? 'warn' : 'info'));
      if (req.four_k) badges.appendChild(makeTag('4K ASK'));
      if (req.season_words) badges.appendChild(makeTag(req.season_words));
      if (req.auto_status === 'has_download') badges.appendChild(makeBadge('Downloading', 'good'));
      if (req.auto_status === 'waiting_delay') badges.appendChild(makeBadge('Fallback wait', 'warn'));
      if (req.direct_count > 0 && best && best.quality_label) badges.appendChild(makeTag(best.quality_label));
      if (best && best.source_badge) badges.appendChild(makeTag(best.source_badge));
      if (best && best.scheduled && !canExpand) badges.appendChild(makeBadge(best.auto_scheduled ? 'Auto Rec' : 'Rec', 'rec'));
      if (hasAirings && req.airings.length > 1) badges.appendChild(makeTag(req.airings.length + ' airings'));
      tl.appendChild(badges);
      main.appendChild(tl);

      const subParts = [];
      if (req.asked_by) subParts.push('Requested by ' + req.asked_by);
      if (best) {
        subParts.push('Next: ' + fmtDay(best.time) + ', ' + fmtTime(best.time, best.duration) + ' on Ch ' + best.channel);
      } else {
        subParts.push('No upcoming airings in guide');
      }
      if (req.scheduled_count > 0) subParts.push(req.scheduled_count + ' scheduled');
      main.appendChild(el('div', 'row-sub', subParts.join(' · ')));
      row.appendChild(main);

      if (isOwner) {
        const actions = el('div', 'actions');
        if (best && !best.scheduled) {
          if (req.state === 'asked') {
            const ab = el('button', 'btn primary', canExpand ? 'Approve & Record Next' : 'Approve & Record');
            ab.type = 'button';
            ab.addEventListener('click', function () { approveAndRecordAction(req, best, ab); });
            actions.appendChild(ab);
          } else {
            const rb = el('button', 'btn primary', canExpand ? 'Record Next' : 'Record');
            rb.type = 'button';
            rb.addEventListener('click', function () { recordReqAction(req.ask_id, best.ref, rb); });
            actions.appendChild(rb);
          }
        }
        const db = el('button', 'btn', 'Dismiss');
        db.type = 'button';
        db.addEventListener('click', function () {
          act('dismiss_request', { ask_id: req.ask_id }).then(function () { loadRequests(); });
        });
        actions.appendChild(db);
        row.appendChild(actions);
      }
      card.appendChild(row);

      if (isOpen) {
        req.airings.forEach(function (a) {
          card.appendChild(renderReqAiringRow(req, a, isOwner));
        });
      }
      return card;
    }

    function renderReqTier(title, list, isOwner, collapsible, isOpen, onToggle) {
      if (!list || list.length === 0) return null;
      const section = el('div', 'tier');
      const head = el('div', 'tier-head');
      if (collapsible) {
        const btn = el('button', 'group-toggle', '');
        btn.type = 'button';
        btn.setAttribute('aria-expanded', String(isOpen));
        btn.appendChild(makeChevron(isOpen));
        btn.appendChild(el('span', 'tier-title', title));
        btn.appendChild(makeTag(String(list.length)));
        btn.addEventListener('click', onToggle);
        head.appendChild(btn);
      } else {
        head.appendChild(el('span', 'tier-title', title));
        head.appendChild(makeTag(String(list.length)));
      }
      section.appendChild(head);
      if (collapsible && !isOpen) return section;
      list.forEach(function (r) {
        section.appendChild(renderReqCard(r, isOwner));
      });
      return section;
    }

    function renderRequests(data) {
      requestsPanel.replaceChildren();
      const summary = el('div', 'opp-summary');
      const meta = el('div', 'opp-summary-meta');
      const modeLabel = data.auto_mode === 'fallback_after_delay'
        ? 'fallback ' + (data.fallback_delay_min || 30) + 'm'
        : (data.auto_mode || 'off').replace(/_/g, ' ');
      if (data.running) {
        meta.appendChild(el('span', '', 'Matching open requests against Channels DVR...'));
      } else if (data.updated_at) {
        const when = new Date(data.updated_at * 1000).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
        meta.appendChild(el('span', '', 'Updated ' + when));
        meta.appendChild(el('span', '', '· ' + (data.pending_count || 0) + ' waiting · ' + (data.approved_count || 0) + ' approved · ' + (data.airing_soon_count || 0) + ' airing soon'));
        meta.appendChild(makeBadge('Auto-record: ' + modeLabel, data.auto_mode && data.auto_mode !== 'off' ? 'info' : ''));
      } else {
        meta.appendChild(el('span', '', 'No request check run yet'));
        meta.appendChild(makeBadge('Auto-record: ' + modeLabel, ''));
      }
      summary.appendChild(meta);

      if (data.is_owner) {
        const btn = el('button', 'btn primary', data.running ? 'Refreshing...' : 'Refresh');
        btn.type = 'button';
        btn.disabled = !!data.running;
        btn.addEventListener('click', function () {
          btn.disabled = true;
          act('refresh_requests', {}).then(function (r) {
            if (r.ok) { toast(r.message || 'Refreshing requests', 'ok'); loadRequests(); }
            else toast(r.error || 'Could not refresh', 'error');
          });
        });
        summary.appendChild(btn);
      }
      requestsPanel.appendChild(summary);

      if (data.error) {
        const errBox = el('div', 'banner');
        errBox.appendChild(el('div', 'row-title', 'Request check error'));
        errBox.appendChild(el('div', 'row-sub', data.error));
        requestsPanel.appendChild(errBox);
      }

      const filters = el('div', 'filter-bar');
      filters.appendChild(makeReqFilterPills('state', [['all', 'All'], ['asked', 'Waiting'], ['approved', 'Approved']]));
      filters.appendChild(makeReqFilterPills('match', [['airing', 'Airing Soon'], ['all', 'All Open']]));
      filters.appendChild(makeReqFilterPills('media', [['all', 'All Media'], ['movie', 'Movies'], ['show', 'TV']]));
      requestsPanel.appendChild(filters);

      const items = (data.requests || []).filter(function (r) {
        if (r.dismissed) return false;
        if (reqFilter.state !== 'all' && r.state !== reqFilter.state) return false;
        if (reqFilter.media !== 'all' && r.kind !== reqFilter.media) return false;
        if (reqFilter.match === 'airing' && (!r.airings || r.airings.length === 0)) return false;
        return true;
      });

      if (items.length === 0) {
        requestsPanel.appendChild(el('div', 'empty', data.running ? 'Checking requests...' : 'No matching open requests found.'));
        return;
      }

      const waitingDirect = items.filter(function (r) { return r.state === 'asked' && r.direct_count > 0; });
      const approvedDirect = items.filter(function (r) { return r.state === 'approved' && r.direct_count > 0; });
      const fastOnly = items.filter(function (r) { return r.direct_count === 0 && r.fast_count > 0; });
      const noAirings = items.filter(function (r) { return !r.airings || r.airings.length === 0; });

      const t1 = renderReqTier('Waiting for Approval · Airing Soon', waitingDirect, data.is_owner, false, true, null);
      if (t1) requestsPanel.appendChild(t1);
      const t2 = renderReqTier('Approved · Ready to Record', approvedDirect, data.is_owner, false, true, null);
      if (t2) requestsPanel.appendChild(t2);
      const t3 = renderReqTier('FAST Channels Only (Pluto / Samsung)', fastOnly, data.is_owner, true, reqFastOpen, function () {
        reqFastOpen = !reqFastOpen;
        renderRequests(data);
      });
      if (t3) requestsPanel.appendChild(t3);
      if (reqFilter.match === 'all') {
        const t4 = renderReqTier('No Upcoming Airings', noAirings, data.is_owner, false, true, null);
        if (t4) requestsPanel.appendChild(t4);
      }
    }
  }

  function initRecord() {
    const heading = document.getElementById('title-heading');
    const sub = document.getElementById('title-sub');
    const root = document.getElementById('record-root');
    const openBtn = document.getElementById('open-dvr');
    openBtn.addEventListener('click', function () {
      parent.postMessage({ id: 1, open: '/add-ons/channels-dvr/dvr' }, '*');
    });

    const titleId = params.get('title_id') || '';
    const kind = params.get('kind') || 'movie';
    let selectedSeries = '';

    if (!boot.isOwner) {
      sub.textContent = 'Owner access required';
      root.appendChild(el('div', 'empty', 'Only the server owner can view or schedule Channels DVR recordings.'));
      return;
    }

    if (!titleId) {
      sub.textContent = 'No title selected.';
      root.appendChild(el('div', 'empty', 'Open this page from a movie or show menu in your Library, or use the Channels DVR page to search the guide.'));
      return;
    }

    function render(data) {
      root.replaceChildren();
      if (!data.ok) {
        sub.textContent = data.error || 'Could not load title';
        root.appendChild(el('div', 'empty', data.error || 'Could not match this title in Channels DVR.'));
        return;
      }
      const t = data.title || {};
      heading.textContent = t.name + (t.year ? ' (' + t.year + ')' : '');
      sub.textContent = (data.is_owner ? '' : 'Read-only view · ') + ((data.airings || []).length) + ' upcoming airings · ' + ((data.matched_jobs || []).length) + ' scheduled';

      if (data.matched_jobs && data.matched_jobs.length > 0) {
        root.appendChild(el('h2', '', 'Already Scheduled'));
        const jc = el('div', 'card');
        data.matched_jobs.forEach(function (j) {
          const row = el('div', 'row');
          const main = el('div', 'row-main');
          const tl = el('div', 'row-title', (j.Airing && j.Airing.EpisodeTitle) || j.Name);
          tl.appendChild(el('span', 'badges')).appendChild(makeBadge('REC', 'rec'));
          main.appendChild(tl);
          const ch = (j.Airing && j.Airing.Channel) || (j.Channels && j.Channels[0]) || '';
          main.appendChild(el('div', 'row-sub', fmtDay(j.Time) + ', ' + fmtTime(j.Time, j.Duration) + (ch ? ' · Ch ' + ch : '')));
          row.appendChild(main);
          if (data.is_owner) {
            const actBox = el('div', 'actions');
            actBox.appendChild(confirmButton('Cancel', 'Confirm cancel', 'danger', function () {
              return act('delete_job', { id: j.ID }).then(function (r) {
                if (r.ok) { toast('Cancelled recording', 'ok'); load(); }
                else toast(r.error || 'Could not cancel', 'error');
              });
            }));
            row.appendChild(actBox);
          }
          jc.appendChild(row);
        });
        root.appendChild(jc);
      }

      if (data.ambiguous && data.candidates && data.candidates.length > 1) {
        const banner = el('div', 'banner');
        banner.appendChild(el('div', 'row-title', 'Multiple guide matches found'));
        banner.appendChild(el('div', 'row-sub', 'Pick the matching Channels DVR entry before scheduling:'));
        const pickRow = el('div', 'actions');
        pickRow.style.marginTop = '8px';
        data.candidates.forEach(function (c) {
          const label = c.title + ' [' + c.source_badge + '] (' + c.count + ')';
          const b = el('button', 'btn' + (selectedSeries === c.series_id ? ' primary' : ''), label);
          b.type = 'button';
          b.addEventListener('click', function () {
            selectedSeries = selectedSeries === c.series_id ? '' : c.series_id;
            render(data);
          });
          pickRow.appendChild(b);
        });
        banner.appendChild(pickRow);
        root.appendChild(banner);
      }

      const isShow = (t.kind || kind) === 'show' || (t.kind || kind) === 'episode';
      const activeCand = (data.candidates || []).find(function (c) { return c.series_id === selectedSeries; }) || (data.candidates && data.candidates.length === 1 ? data.candidates[0] : null);
      if (data.is_owner && isShow && activeCand && activeCand.series_id) {
        const passRow = el('div', 'card');
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        main.appendChild(el('div', 'row-title', 'Series Pass for ' + activeCand.title));
        main.appendChild(el('div', 'row-sub', 'Automatically record new episodes on Channels DVR'));
        row.appendChild(main);
        const actions = el('div', 'actions');
        const pb = el('button', 'btn primary', 'Create Series Pass');
        pb.type = 'button';
        pb.addEventListener('click', function () {
          pb.disabled = true;
          act('create_pass', { series_id: activeCand.series_id, name: activeCand.title, all_eps: false }).then(function (r) {
            if (r.ok) { toast('Created Series Pass', 'ok'); load(); }
            else toast(r.error || 'Could not create pass', 'error');
          }).finally(function () { pb.disabled = false; });
        });
        actions.appendChild(pb);
        row.appendChild(actions);
        passRow.appendChild(row);
        root.appendChild(passRow);
      }

      root.appendChild(el('h2', '', 'Upcoming Airings'));
      const airings = (data.airings || []).filter(function (a) {
        return !selectedSeries || a.series_id === selectedSeries;
      });
      if (airings.length === 0) {
        root.appendChild(el('div', 'empty', 'No upcoming airings found in Channels DVR (excluding Tunarr and Virtual channels).'));
        return;
      }
      const card = el('div', 'card');
      airings.forEach(function (a) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        const tl = el('div', 'row-title', a.episode_title || a.title);
        const badges = el('span', 'badges');
        if (a.scheduled) badges.appendChild(makeBadge('REC', 'rec'));
        if (a.likely_upgrade) badges.appendChild(makeBadge('UPGRADE', 'good'));
        if (a.quality_label) badges.appendChild(makeTag(a.quality_label));
        if (a.confidence === 'ambiguous') badges.appendChild(makeBadge('CHECK MATCH', 'warn'));
        if (a.source_badge) badges.appendChild(makeTag(a.source_badge));
        tl.appendChild(badges);
        main.appendChild(tl);
        const subParts = [fmtDay(a.time) + ', ' + fmtTime(a.time, a.duration), 'Ch ' + a.channel];
        if (a.season_number || a.episode_number) subParts.push('S' + a.season_number + 'E' + a.episode_number);
        if (a.reason) subParts.push(a.reason);
        main.appendChild(el('div', 'row-sub', subParts.join(' · ')));
        row.appendChild(main);

        if (data.is_owner && !a.scheduled) {
          const actions = el('div', 'actions');
          const b = el('button', 'btn primary', 'Record this airing');
          b.type = 'button';
          b.addEventListener('click', function () {
            b.disabled = true;
            act('record_airing', { ref: a.ref }).then(function (r) {
              if (r.ok) { toast('Scheduled recording', 'ok'); load(); }
              else toast(r.error || 'Could not schedule', 'error');
            }).finally(function () { b.disabled = false; });
          });
          actions.appendChild(b);
          row.appendChild(actions);
        }
        card.appendChild(row);
      });
      root.appendChild(card);
    }

    function load() {
      rpc('title/' + encodeURIComponent(titleId) + '/' + encodeURIComponent(kind)).then(render).catch(function (err) {
        sub.textContent = 'Error: ' + err.message;
      });
    }

    load();
  }

  if (document.body.dataset.page === 'record') initRecord();
  else initDVR();
})();
