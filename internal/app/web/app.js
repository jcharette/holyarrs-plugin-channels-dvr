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
      const timer = setTimeout(function () {
        if (!pending[cb]) return;
        delete pending[cb];
        script.remove();
        reject(new Error('Request timed out'));
      }, 12000);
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
    const searchForm = document.getElementById('search-form');
    const searchInput = document.getElementById('search-input');
    const searchResults = document.getElementById('search-results');

    let oppPollTimer = null;
    let oppFilter = { kind: 'all', media: 'all', source: 'all' };
    let lastOppData = null;

    function stopOppPoll() {
      if (oppPollTimer) {
        clearTimeout(oppPollTimer);
        oppPollTimer = null;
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
        document.getElementById('panel-search').classList.toggle('hidden', name !== 'search');
        stopOppPoll();
        if (name === 'recordings') loadRecordings();
        if (name === 'opportunities') loadOpportunities();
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
          if (j.category && j.category !== 'other') badges.appendChild(makeBadge(j.category.toUpperCase()));
          if (j.source_badge) badges.appendChild(makeBadge(j.source_badge));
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
        badges.appendChild(makeBadge(r.num_jobs + ' jobs'));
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
        if (a.category && a.category !== 'other') badges.appendChild(makeBadge(a.category.toUpperCase()));
        if (a.quality_label) badges.appendChild(makeBadge(a.quality_label));
        if (a.source_badge) badges.appendChild(makeBadge(a.source_badge));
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

    function renderRecordings(data) {
      recordingsPanel.replaceChildren();
      if (!data.folder_granted) {
        const warn = el('div', 'banner');
        warn.appendChild(el('div', 'row-title', 'DVR folder not granted yet'));
        warn.appendChild(el('div', 'row-sub', 'Open Add-ons → Channels DVR → Access and grant the read-only dvr folder (for example /data/pool/DVR) to enable importing recordings.'));
        recordingsPanel.appendChild(warn);
      }
      if (!data.recordings || data.recordings.length === 0) {
        recordingsPanel.appendChild(el('div', 'empty', 'No finished recordings found in Channels DVR yet.'));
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
        dismissed: ['Dismissed', ''],
        failed: ['Failed', 'rec']
      };
      const card = el('div', 'card');
      data.recordings.forEach(function (rec) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        const tl = el('div', 'row-title', rec.title);
        const badges = el('span', 'badges');
        const stMeta = statusLabels[rec.status] || [rec.status, ''];
        badges.appendChild(makeBadge(stMeta[0], stMeta[1]));
        if (rec.quality_label) badges.appendChild(makeBadge(rec.quality_label));
        if (rec.source_badge) badges.appendChild(makeBadge(rec.source_badge));
        if (rec.processed || rec.comskip_count > 0) badges.appendChild(makeBadge('Comskip ' + rec.comskip_count, 'good'));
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

        if (data.is_owner && data.folder_granted && rec.completed && rec.status !== 'imported' && rec.status !== 'skipped_sports') {
          const actions = el('div', 'actions');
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
            actions.appendChild(el('button', 'btn', 'Dismiss'));
            actions.lastChild.type = 'button';
            actions.lastChild.addEventListener('click', function () {
              act('dismiss_recording', { file_id: rec.file_id }).then(function () { loadRecordings(); });
            });
          }
          row.appendChild(actions);
        }
        card.appendChild(row);
      });
      recordingsPanel.appendChild(card);
    }

    function loadOpportunities() {
      rpc('opportunities').then(function (data) {
        lastOppData = data;
        renderOpportunities(data);
        stopOppPoll();
        if (data.running && !opportunitiesPanel.classList.contains('hidden')) {
          oppPollTimer = setTimeout(loadOpportunities, 2000);
        }
      }).catch(function (err) {
        opportunitiesPanel.replaceChildren(el('div', 'empty', err.message));
      });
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

    function renderOpportunities(data) {
      opportunitiesPanel.replaceChildren();

      const summary = el('div', 'filter-bar');
      const info = el('div', 'row-sub');
      const modeLabel = (data.auto_record_mode || 'off').replace(/_/g, ' ');
      if (data.running) {
        info.textContent = 'Scanning library against Channels DVR guide...';
      } else if (data.scanned_at) {
        const when = new Date(data.scanned_at * 1000).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
        info.textContent = 'Last scan ' + when + ' (' + (data.duration_ms || 0) + 'ms) · ' + (data.missing_count || 0) + ' missing · ' + (data.upgrade_count || 0) + ' upgrades · ' + (data.devices_scanned || 0) + ' lineups · Auto-record: ' + modeLabel;
      } else {
        info.textContent = 'No scan run yet · Auto-record: ' + modeLabel;
      }
      summary.appendChild(info);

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
      filters.appendChild(renderFilterPills('source', [['all', 'All Sources'], ['nonfast', 'Non-FAST'], ['fast', 'FAST']]));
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

      const card = el('div', 'card');
      items.forEach(function (o) {
        const row = el('div', 'row');
        const main = el('div', 'row-main');
        let heading = o.title_name;
        if (o.media_kind === 'movie' && o.year) heading += ' (' + o.year + ')';
        else if (o.season || o.episode) heading += ' S' + String(o.season).padStart(2, '0') + 'E' + String(o.episode).padStart(2, '0');
        const tl = el('div', 'row-title', heading);
        const badges = el('span', 'badges');
        badges.appendChild(makeBadge(o.kind === 'upgrade' ? 'UPGRADE' : 'MISSING', o.kind === 'upgrade' ? 'good' : 'warn'));
        if (o.scheduled) badges.appendChild(makeBadge(o.auto_scheduled ? 'AUTO REC' : 'REC', 'rec'));
        if (o.kind === 'upgrade' && o.current_quality) badges.appendChild(makeBadge(o.current_quality + ' → ' + o.broadcast_label));
        else if (o.broadcast_label) badges.appendChild(makeBadge(o.broadcast_label));
        if (o.source_badge) badges.appendChild(makeBadge(o.source_badge));
        if (!o.high_confidence) badges.appendChild(makeBadge('CHECK YEAR', 'warn'));
        tl.appendChild(badges);
        main.appendChild(tl);

        const sub = [fmtDay(o.time) + ', ' + fmtTime(o.time, o.duration), 'Ch ' + o.channel];
        if (o.episode_title) sub.push(o.episode_title);
        main.appendChild(el('div', 'row-sub', sub.join(' · ')));
        row.appendChild(main);

        if (data.is_owner && !o.scheduled) {
          const actions = el('div', 'actions');
          const recBtn = el('button', 'btn primary', o.kind === 'upgrade' ? 'Record Upgrade' : 'Record');
          recBtn.type = 'button';
          recBtn.addEventListener('click', function () {
            recBtn.disabled = true;
            act('record_opportunity', {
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
            }).finally(function () { recBtn.disabled = false; });
          });
          actions.appendChild(recBtn);

          const disBtn = el('button', 'btn', 'Dismiss');
          disBtn.type = 'button';
          disBtn.addEventListener('click', function () {
            act('dismiss_opportunity', { key: o.key }).then(function () { loadOpportunities(); });
          });
          actions.appendChild(disBtn);
          row.appendChild(actions);
        }
        card.appendChild(row);
      });
      opportunitiesPanel.appendChild(card);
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
        if (a.quality_label) badges.appendChild(makeBadge(a.quality_label));
        if (a.confidence === 'ambiguous') badges.appendChild(makeBadge('CHECK MATCH', 'warn'));
        if (a.source_badge) badges.appendChild(makeBadge(a.source_badge));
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
