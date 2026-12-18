/* Watchtower colour mockups - shared screen definitions. */
(function () {
  const STAR_SVG = '<svg viewBox="0 0 64 64" aria-hidden="true"><defs><linearGradient id="sg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#FFE3A8"/><stop offset="0.55" stop-color="#F5A623"/><stop offset="1" stop-color="#E07B14"/></linearGradient></defs><path fill="url(#sg)" d="M32 2c2.2 14.4 8.6 22.8 22 26.6C40.6 32.4 34.2 40.8 32 58 29.8 40.8 23.4 32.4 10 28.6 23.4 24.8 29.8 16.4 32 2Z"/><path fill="#FFD58A" opacity="0.9" d="M54 44c.7 4.9 2.9 7.7 7.4 9-4.5 1.3-6.7 4.1-7.4 9-.7-4.9-2.9-7.7-7.4-9 4.5-1.3 6.7-4.1 7.4-9Z"/><circle cx="9" cy="50" r="2.2" fill="#F5A623"/></svg>';
  const STAR_SMALL = '<svg viewBox="0 0 64 64" width="14" height="14" aria-hidden="true"><path fill="#F5A623" d="M32 2c2.2 14.4 8.6 22.8 22 26.6C40.6 32.4 34.2 40.8 32 58 29.8 40.8 23.4 32.4 10 28.6 23.4 24.8 29.8 16.4 32 2Z"/></svg>';

  const STAR_ICON = '<svg viewBox="0 0 24 24" width="13" height="13" style="vertical-align:-1px" aria-hidden="true"><path fill="currentColor" d="M12 1c.8 5.4 3.2 8.6 8.3 10-5.1 1.4-7.5 4.6-8.3 10-.8-5.4-3.2-8.6-8.3-10 5.1-1.4 7.5-4.6 8.3-10Z"/></svg>';
  const CLOUD_ICON = '<svg viewBox="0 0 24 24" width="13" height="13" style="vertical-align:-2px" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" d="M7 18h10a4 4 0 0 0 .6-7.95A5.5 5.5 0 0 0 7 8.6 4.7 4.7 0 0 0 7 18Z"/></svg>';
  const REPLAY_ICON = '<svg viewBox="0 0 24 24" width="12" height="12" style="vertical-align:-1px" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" d="M4 10a8 8 0 1 1 2.3 6.3M4 4v6h6"/></svg>';
  const LOCAL_ICON = '<svg viewBox="0 0 24 24" width="12" height="12" style="vertical-align:-2px" aria-hidden="true"><rect x="3" y="4" width="18" height="12" rx="2" fill="none" stroke="currentColor" stroke-width="1.9"/><path d="M8 20h8M12 16v4" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/></svg>';

  function bars(heights, hotIdx, cls) {
    return '<div class="activity-strip ' + (cls || '') + '">' +
      heights.map(function (h, i) { return '<i class="' + (hotIdx.indexOf(i) >= 0 ? 'hot' : '') + '" style="height:' + h + '%"></i>'; }).join('') +
      '</div>';
  }

  function titlebar(who, rightText, tab) {
    return '<div class="titlebar">' +
      '<div class="tl-dots"><i></i><i></i><i></i></div>' +
      '<span class="tl-brand"><span class="spark">' + STAR_ICON + '</span> Star Desktop</span>' +
      '<span class="tl-sep">/</span>' +
      '<span class="tl-tab">' + (tab || 'Watchtower') + '</span>' +
      '<div class="tl-right"><span class="who">' + who + '</span><span class="tl-sep">·</span><span>' + rightText + '</span></div>' +
      '</div>';
  }

  function head(summary, liveText, title) {
    return '<div class="tui-head">' +
      '<div class="tui-head-row">' +
        '<div class="wt-title">' + (title || 'Watchtower') + '</div>' +
        (summary ? '<div class="wt-counts">' + summary + '</div>' : '') +
        '<div class="wt-live"><span class="live-dot"></span> ' + (liveText || 'live · updated just now') + '</div>' +
      '</div>' +
      '<div class="wt-rule"></div>' +
      '</div>';
  }

  function keys(items, right) {
    return '<div class="tui-foot">' +
      items.map(function (it) {
        if (it.k) return '<span class="keys"><span class="k' + (it.gold ? ' gold' : '') + '">' + it.k + '</span><span class="lbl">' + it.l + '</span></span>';
        return '<span class="lbl">' + it.t + '</span>';
      }).join('<span class="foot-sep">·</span>') +
      (right ? '<span class="right">' + right + '</span>' : '') +
      '</div>';
  }

  function swirlTitle() {
    return '<div class="tui-sub">' +
      '<span class="tag-inline">Watchtower</span>' +
      '<span class="sep">·</span><span>issue #48</span>' +
      '<span class="right">colour mockups · dark theme · star gold #F5A623</span>' +
      '</div>';
  }

  const summaryMain =
    '<span class="c-running">2 running</span><span class="sep">·</span>' +
    '<span class="c-waiting">2 waiting on you</span><span class="sep">·</span>' +
    '<span class="c-done">1 to read</span><span class="sep">·</span>' +
    '<span class="c-failed">1 failed</span>';

  /* ------------------------------------------------------------------ */
  /* 1. Main canvas                                                      */
  /* ------------------------------------------------------------------ */
  const screen1 = `
  <div class="screen" id="s1">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower')}
      ${head(summaryMain, 'live · updated just now')}
      <div class="tui-body">
        <div class="canvas">
          <div class="card state-waiting" style="left:44px;top:16px;width:480px;">
            <div class="card-head"><span class="glyph">○</span> WAITING ON YOU <span class="age">1m 20s</span></div>
            <div class="card-title-row"><div class="card-title">Approve release upload</div><span class="tag local">local</span></div>
            <div class="card-project">genlabsai/star</div>
            <div class="card-place">this machine · deca-2.6-mini</div>
            <div class="card-activity question"><span class="arrow">?</span><span>Approve the release upload?</span></div>
            <div class="card-hint">enter to answer here</div>
            ${bars([18,34,46,40,56,50,72,64,86,70,92,78,88,66,74,58,64,52,60,44,50,38,42,30,36,26,30,22,26,20], [8,9,10,11,12], 'gold')}
            <div class="strip-label"><span>activity</span><span>2 helpers dispatched</span></div>
          </div>

          <div class="card state-waiting selected" style="left:590px;top:4px;width:540px;">
            <div class="card-head"><span class="glyph">○</span> WAITING ON YOU <span class="age">40s</span></div>
            <div class="card-title-row"><div class="card-title">Cloud release check</div><span class="tag cloud">cloud</span></div>
            <div class="card-project">genlabsai/deploy</div>
            <div class="card-place">cloud · deca-2.5-mini</div>
            <div class="card-activity question"><span class="arrow">?</span><span>The bundle is built. I need a human to approve the upload…</span></div>
            <div class="card-hint">enter to open live view</div>
            <div class="chip-row">
              <span class="chip gold">○ question waiting</span>
              <span class="chip">thread 92be36ec</span>
              <span class="chip green"><span class="live-dot"></span> live · runner attached</span>
            </div>
            ${bars([12,22,18,30,36,28,46,40,54,48,62,58,74,66,80,72,88,76,94,82,90,78,84,70,76,62,68,54,58,48], [16,17,18,19], 'gold')}
            <div class="strip-label"><span>activity</span><span>last update 4s ago</span></div>
          </div>

          <div class="card state-done" style="left:92px;top:318px;width:420px;">
            <div class="card-head"><span class="glyph">✓</span> DONE <span class="unread">unread</span> <span class="age">ended 8m ago</span></div>
            <div class="card-title-row"><div class="card-title">Login page copy</div><span class="tag local">local</span></div>
            <div class="card-activity result"><span class="arrow">→</span><span>Copy updated and all 42 tests pass.</span></div>
            <div class="card-place" style="margin-top:8px;margin-bottom:0;">this machine · deca-2.6-mini</div>
          </div>

          <div class="card state-running" style="left:1072px;top:318px;width:300px;">
            <div class="card-head"><span class="glyph">●</span> RUNNING <span class="age">2m 14s</span></div>
            <div class="card-title-row"><div class="card-title" style="font-size:17px;">Fix checkout retry</div></div>
            <div class="card-activity"><span class="arrow">›</span><span>Reading payment/service…</span></div>
            <div class="card-place" style="margin-top:7px;margin-bottom:0;">this machine · deca-2.6-mini</div>
          </div>

          <div class="card state-running" style="left:566px;top:322px;width:470px;">
            <div class="card-head"><span class="glyph">●</span> RUNNING <span class="age">1m 42s</span></div>
            <div class="card-title-row"><div class="card-title">Nightly orb smoke run</div><span class="tag cloud">cloud</span></div>
            <div class="card-project">genlabsai/star</div>
            <div class="card-place" style="margin-bottom:5px;">cloud · deca-2.6-mini</div>
            <div class="card-activity"><span class="arrow">›</span><span>bash · Run the user's exact command</span></div>
            <div class="chip-row">
              <span class="chip green"><span class="live-dot"></span> live</span>
              <span class="chip">runner attached</span>
              <span class="chip blue">2 viewing</span>
              <span class="chip">thread 92be36ec</span>
            </div>
            ${bars([34,48,40,58,52,66,60,74,68,82,76,90,84,78,64,72,58,54,46,50,42,38,44,36], [11,12,13], 'blue')}
          </div>

          <div class="card state-failed" style="left:36px;top:540px;width:450px;">
            <div class="card-head"><span class="glyph">✕</span> FAILED <span class="age">ended 22m ago</span></div>
            <div class="card-title-row"><div class="card-title">Migrate billing schema</div><span class="tag local">local</span></div>
            <div class="card-activity result"><span class="arrow">→</span><span>Migration failed: column invoice_id already exists</span></div>
            <div class="card-place" style="margin-top:8px;margin-bottom:0;">this machine · deca-2.5-mini</div>
          </div>

          <div class="canvas-note"><span class="line"></span> 6 agents on the account · 2 here · 2 cloud · cards move with what needs you</div>
        </div>
      </div>
      ${keys([
        { k: 'enter', l: 'open', gold: true }, { k: '←↑↓→', l: '/ hjkl move' }, { k: 'shift+↑↓→', l: '/ HJKL pan' }, { k: 'esc', l: 'exit' }, { k: 'q', l: 'close' }
      ])}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 2. Cloud card detail                                                */
  /* ------------------------------------------------------------------ */
  const screen2 = `
  <div class="screen" id="s2">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower')}
      ${head(summaryMain, 'live · updated just now')}
      <div class="tui-sub">
        <span class="tag-inline">Cloud card detail</span>
        <span class="sep">·</span><span>Nightly orb smoke run</span><span class="sep">·</span><span>cloud · deca-2.6-mini</span>
        <span class="right">thread 92be36ec · run ebb4bfbe</span>
      </div>
      <div class="tui-body detail-body">
        <div class="canvas">
          <div class="card state-waiting dimmed" style="left:44px;top:16px;width:480px;">
            <div class="card-head"><span class="glyph">○</span> WAITING ON YOU <span class="age">1m 20s</span></div>
            <div class="card-title-row"><div class="card-title">Approve release upload</div></div>
            <div class="card-project">genlabsai/star</div>
            <div class="card-place">this machine · deca-2.6-mini</div>
            <div class="card-activity question"><span class="arrow">?</span><span>Approve the release upload?</span></div>
            <div class="card-hint">enter to answer here</div>
          </div>
          <div class="card state-done dimmed" style="left:92px;top:318px;width:420px;">
            <div class="card-head"><span class="glyph">✓</span> DONE <span class="age">ended 8m ago</span></div>
            <div class="card-title-row"><div class="card-title">Login page copy</div></div>
            <div class="card-activity result"><span class="arrow">→</span><span>Copy updated and all 42 tests pass.</span></div>
            <div class="card-place" style="margin-top:8px;margin-bottom:0;">this machine · deca-2.6-mini</div>
          </div>
          <div class="card state-failed dimmed" style="left:36px;top:540px;width:450px;">
            <div class="card-head"><span class="glyph">✕</span> FAILED <span class="age">ended 22m ago</span></div>
            <div class="card-title-row"><div class="card-title">Migrate billing schema</div></div>
            <div class="card-activity result"><span class="arrow">→</span><span>Migration failed: column invoice_id already exists</span></div>
          </div>
          <div class="sheet-scrim"></div>
          <div class="detail-sheet" style="top:0;right:8px;bottom:0;">
            <div class="ds-top"><span class="glyph" style="color:var(--gold);">${STAR_ICON}</span> Cloud card · detail <span class="right">opened from the canvas</span></div>
            <div class="ds-title-row">
              <div>
                <div class="ds-title">Nightly orb smoke run</div>
                <div class="ds-sub" style="margin-top:7px;">genlabsai/star · cloud · deca-2.6-mini</div>
              </div>
              <div class="state-badge state-running" style="margin-top:4px;"><span class="glyph">●</span> RUNNING <span class="age">1m 42s</span></div>
            </div>
            <div class="ds-box">
              <div class="ds-label">Where it runs</div>
              <div class="ds-grid">
                <div class="ds-kv"><div class="k">Place</div><div class="v cloudv" style="font-size:12.5px;"><span class="glyph">${CLOUD_ICON}</span> cloud · api.genlabs.dev</div></div>
                <div class="ds-kv"><div class="k">Model</div><div class="v">deca-2.6-mini</div></div>
                <div class="ds-kv"><div class="k">Thread</div><div class="v mono">92be36ec-8146-4beb</div></div>
                <div class="ds-kv"><div class="k">Run</div><div class="v mono">ebb4bfbe-560b-4ae6</div></div>
                <div class="ds-kv"><div class="k">Runner</div><div class="v"><span class="live-dot"></span> live · attached</div></div>
                <div class="ds-kv"><div class="k">Viewers</div><div class="v">2 · you and the terminal</div></div>
                <div class="ds-kv"><div class="k">Queue</div><div class="v">0 prompts queued</div></div>
                <div class="ds-kv"><div class="k">Helpers</div><div class="v">0 dispatched</div></div>
              </div>
            </div>
            <div class="ds-box" style="border-color:rgba(92,200,255,0.24);">
              <div class="ds-label" style="color:#6FA8C7;">What it is doing now</div>
              <div class="ds-activity"><span class="arrow">›</span><span>bash · Run the user's exact command</span></div>
              <div class="ds-cmd"><span class="p">$</span>sleep 20; echo WATCHTOWER-LIVE-PROOF</div>
              ${bars([18,30,24,38,34,48,42,58,50,66,60,74,68,82,74,88,80,92,84,76,68,72,62,56,48,52,44,38,42,34], [15,16,17], 'blue')}
              <div class="strip-label"><span>00:52:28</span><span>live activity · 00:53:10</span></div>
            </div>
            <div class="ds-actions">
              <div class="ds-action primary"><span class="k">enter</span> Open live view</div>
              <div class="ds-action"><span class="k">p</span> Send a prompt</div>
              <div class="ds-action danger"><span class="k">x</span> Stop the run</div>
              <div class="ds-action"><span class="k">esc</span> Back to canvas</div>
            </div>
            <div class="ds-foot"><span class="live-dot"></span> Streaming, replay, answers and prompts are live in the thread view.</div>
          </div>
        </div>
      </div>
      ${keys([
        { k: 'enter', l: 'open live view', gold: true }, { k: 'p', l: 'prompt' }, { k: 'x', l: 'stop run' }, { k: 'esc', l: 'back' }, { k: 'q', l: 'close' }
      ], 'cloud thread 92be36ec · run ebb4bfbe')}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 3. Live cloud thread with streaming + replay                        */
  /* ------------------------------------------------------------------ */
  const screen3 = `
  <div class="screen" id="s3">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower / live thread')}
      ${head('<span class="state-badge state-running" style="margin-left:2px;"><span class="glyph">●</span> RUNNING <span class="age">1m 42s</span></span>', 'live · updated just now')}
      <div class="tui-sub">
        <span class="tag-inline">Nightly orb smoke run</span><span class="sep">·</span>
        <span class="tag cloud">cloud</span><span>deca-2.6-mini</span><span class="sep">·</span>
        <span class="c-running">● live</span><span class="sep">·</span><span>runner attached</span><span class="sep">·</span><span>live view</span>
        <span class="right">thread 92be36ec · run ebb4bfbe · 2 viewing</span>
      </div>
      <div class="detail-body" style="flex:1 1 auto;display:flex;flex-direction:column;min-height:0;padding-top:14px;gap:12px;">
        <div class="replay-bar">
          <span class="replay-tag"><span class="glyph">${REPLAY_ICON}</span> REPLAY</span>
          <div class="replay-track">
            <div class="rail"><div class="fill"></div></div>
            <span class="tick" style="left:18%"></span><span class="tick" style="left:36%"></span><span class="tick" style="left:54%"></span><span class="tick" style="left:72%"></span>
            <span class="knob"></span>
            <span class="live-edge"></span>
          </div>
          <span class="replay-count"><b>12</b> of <b>68</b> updates · replayed from cursor 0, now at the live edge</span>
          <span class="replay-right"><span class="chip violet">space pause</span><span class="chip">r replay from start</span></span>
        </div>
        <div class="transcript">
          <div class="msg user">
            <div class="when">00:52:28</div>
            <div>
              <div class="who"><span class="dot"></span> you</div>
              <div class="text">Use the bash tool to run exactly this command: <code>sleep 20; echo WATCHTOWER-LIVE-PROOF</code>. Do not inspect any repository or run any other command first. After it finishes, reply with the single word DONE.</div>
              <div class="meta-line">sent from Star · recorded as by opencode@genlabs-managed-account.com</div>
            </div>
          </div>
          <div class="msg agent">
            <div class="when">00:52:32</div>
            <div>
              <div class="who"><span class="dot"></span> agent</div>
              <div class="text">Running the command now. I will wait for it to finish and then reply with the single word DONE.</div>
            </div>
          </div>
          <div class="msg tool">
            <div class="when">00:52:33</div>
            <div>
              <div class="who"><span class="dot"></span> tool · bash</div>
              <div class="tool-box">
                <div class="tb-head">
                  <span class="tool-name">bash</span>
                  <span>Run the user's exact command</span>
                  <span class="status">✓ completed · 20.1s</span>
                </div>
                <div class="tb-body"><span class="prompt-char">$</span>sleep 20; echo WATCHTOWER-LIVE-PROOF</div>
                <div class="tb-out"><span class="lbl">output</span>WATCHTOWER-LIVE-PROOF</div>
              </div>
            </div>
          </div>
          <div class="msg assistant-live">
            <div class="when">00:52:57</div>
            <div>
              <div class="who"><span class="dot"></span> agent <span class="streaming-note"><span class="pulse"></span> streaming · 2 new updates</span></div>
              <div class="text">DONE<span class="stream-caret"></span></div>
              <div class="meta-line">delta received on the hub stream · cursor 68 · seq 64</div>
            </div>
          </div>
        </div>
      </div>
      ${keys([
        { t: 'following the hub stream · reconnects with saved cursor if it drops' },
        { k: 'p', l: 'prompt', gold: true }, { k: 'x', l: 'stop run' }, { k: '↑/↓', l: 'scroll' }, { k: 'esc', l: 'back' }, { k: 'q', l: 'close' }
      ])}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 4. Pending question with inline answer box                          */
  /* ------------------------------------------------------------------ */
  const screen4 = `
  <div class="screen" id="s4">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower / live thread')}
      ${head('<span class="state-badge state-waiting" style="margin-left:2px;"><span class="glyph">○</span> WAITING ON YOU <span class="age">18s</span></span>', 'live · updated just now')}
      <div class="tui-sub">
        <span class="tag-inline">Staging banner colour</span><span class="sep">·</span>
        <span class="tag cloud">cloud</span><span>deca-2.6-mini</span><span class="sep">·</span>
        <span class="c-running">● live</span><span class="sep">·</span><span>runner attached</span><span class="sep">·</span><span>live view</span>
        <span class="right">thread cb23e6e2 · run 7c1f9a02 · 1 viewing</span>
      </div>
      <div class="detail-body" style="flex:1 1 auto;display:flex;flex-direction:column;min-height:0;padding-top:14px;gap:12px;">
        <div class="q-panel">
          <div class="q-eyebrow"><span class="glyph">?</span> Question from the cloud agent <span class="qid">question q-b916493097764664 · method ask</span></div>
          <div class="q-title">Which colour should I use for the staging banner?</div>
          <div class="q-desc">The banner sits at the top of every staging page. Pick a colour, or add a note below. Your answer goes straight back to the running agent.</div>
          <div class="q-options">
            <div class="q-option"><span class="swatch blue"></span> Blue <span class="key">1</span></div>
            <div class="q-option selected"><span class="swatch green"></span> Green <span class="picked">✓</span><span class="key">2</span></div>
          </div>
          <div class="answer-box">
            <span class="label">Note (optional)</span>
            <span class="input">Use the darker green so the white text passes contrast.<span class="caret"></span></span>
            <span class="key" style="font-family:var(--mono);font-size:11px;color:#777A90;border:1px solid #2D2D3C;border-radius:5px;padding:1px 6px;">alt+n</span>
          </div>
          <div class="q-foot">
            <span>←/→ choose</span><span class="sep">·</span><span><b style="color:#FFE9BE;">enter</b> send answer</span><span class="sep">·</span><span>esc back</span><span class="sep">·</span>
            <span class="actor">recorded as by opencode@genlabs-managed-account.com</span>
            <span class="right">answer posts to the hub only when it accepts it</span>
          </div>
        </div>
        <div class="transcript">
          <div class="msg user">
            <div class="when">00:52:28</div>
            <div>
              <div class="who"><span class="dot"></span> you</div>
              <div class="text">Add a banner to the staging page that says "Staging — safe to test". Pick a colour that looks good with the dark header.</div>
            </div>
          </div>
          <div class="msg agent">
            <div class="when">00:52:31</div>
            <div>
              <div class="who"><span class="dot"></span> agent</div>
              <div class="text">I can add that. Before I write the CSS, I need a colour from you.</div>
              <div class="meta-line">run paused · waiting for your answer · replay shows all 4 updates so far</div>
            </div>
          </div>
        </div>
      </div>
      ${keys([
        { k: 'enter', l: 'send answer to agent', gold: true }, { k: '←/→', l: 'choose' }, { k: 'alt+n', l: 'note' }, { k: 'esc', l: 'back' }, { k: 'q', l: 'close' }
      ])}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 5. Typing a prompt while busy (queued)                              */
  /* ------------------------------------------------------------------ */
  const screen5 = `
  <div class="screen" id="s5">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower / live thread')}
      ${head('<span class="state-badge state-running" style="margin-left:2px;"><span class="glyph">●</span> RUNNING <span class="age">2m 03s</span></span>', 'live · updated just now')}
      <div class="tui-sub">
        <span class="tag-inline">Nightly orb smoke run</span><span class="sep">·</span>
        <span class="tag cloud">cloud</span><span>deca-2.6-mini</span><span class="sep">·</span>
        <span class="c-running">● live</span><span class="sep">·</span><span>runner attached</span><span class="sep">·</span>
        <span class="c-waiting">1 queued</span><span class="sep">·</span><span>live view</span>
        <span class="right">thread 92be36ec · run ebb4bfbe</span>
      </div>
      <div class="detail-body" style="flex:1 1 auto;display:flex;flex-direction:column;min-height:0;padding-top:14px;gap:12px;">
        <div class="notice gold">
          <span class="ico">✓</span>
          <span><b>Prompt queued at position 1</b> for Nightly orb smoke run; it runs after the active run (recorded as by opencode@genlabs-managed-account.com).</span>
        </div>
        <div class="prompt-box">
          <div class="prompt-eyebrow"><span class="glyph">›</span> Prompt · p <span class="queue-pill"><span class="glyph">○</span> QUEUED · POSITION 1</span></div>
          <div class="prompt-line"><span class="chev">&gt;</span><span class="text">After that, reply with the single word QUEUED. Do not use any tools.<span class="prompt-caret"></span></span></div>
          <div class="prompt-hint"><span><span class="k" style="display:inline-flex;align-items:center;height:19px;padding:0 6px;border-radius:5px;background:#161620;border:1px solid #30303F;color:#D6D7E4;font-family:var(--mono);font-size:10.5px;font-weight:600;">enter</span> sends</span><span class="dot-sep">·</span><span>it queues if the run is busy</span><span class="dot-sep">·</span><span><span class="k" style="display:inline-flex;align-items:center;height:19px;padding:0 6px;border-radius:5px;background:#161620;border:1px solid #30303F;color:#D6D7E4;font-family:var(--mono);font-size:10.5px;font-weight:600;">esc</span> cancels</span></div>
        </div>
        <div class="queued-card">
          <span class="qmark">○</span>
          <div>
            <div class="qt">After that, reply with the single word QUEUED. Do not use any tools.</div>
            <div class="qsub">by opencode@genlabs-managed-account.com · api_key · waits for the active run to finish</div>
          </div>
          <span class="qid">p_5a5ca01316b946a6 · 00:52:30</span>
        </div>
        <div class="transcript">
          <div class="msg user">
            <div class="when">00:52:28</div>
            <div>
              <div class="who"><span class="dot"></span> you</div>
              <div class="text">Use the bash tool to run exactly this command: <code>sleep 20; echo WATCHTOWER-LIVE-PROOF</code>. After it finishes, reply with the single word DONE.</div>
            </div>
          </div>
          <div class="msg tool">
            <div class="when">00:52:33</div>
            <div>
              <div class="who"><span class="dot"></span> tool · bash <span class="streaming-note"><span class="pulse"></span> running</span></div>
              <div class="tool-box">
                <div class="tb-head"><span class="tool-name">bash</span><span>Run the user's exact command</span><span class="status running">● in progress · 17s</span></div>
                <div class="tb-body"><span class="prompt-char">$</span>sleep 20; echo WATCHTOWER-LIVE-PROOF</div>
              </div>
            </div>
          </div>
          <div class="msg user" style="border-style:dashed;border-color:rgba(245,166,35,0.32);opacity:0.86;">
            <div class="when">00:52:30</div>
            <div>
              <div class="who" style="color:var(--gold-soft);"><span class="dot"></span> you · queued</div>
              <div class="text">After that, reply with the single word QUEUED. Do not use any tools.</div>
              <div class="meta-line">not sent yet · starts automatically when the active run ends</div>
            </div>
          </div>
        </div>
      </div>
      ${keys([
        { k: 'enter', l: 'send prompt', gold: true }, { k: 'esc', l: 'cancel prompt' }
      ], 'stream stays live · 68 updates so far')}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 6. Stopped / cancelled with attribution                             */
  /* ------------------------------------------------------------------ */
  const screen6 = `
  <div class="screen" id="s6">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower / live thread')}
      ${head('<span class="state-badge stopped-badge" style="margin-left:2px;"><span class="glyph">–</span> STOPPED <span class="age">ended 00:53:04</span></span>', 'live · updated just now')}
      <div class="tui-sub">
        <span class="tag-inline">Nightly orb smoke run</span><span class="sep">·</span>
        <span class="tag cloud">cloud</span><span>deca-2.6-mini</span><span class="sep">·</span>
        <span class="c-stopped">no live run</span><span class="sep">·</span><span>stopped by you</span><span class="sep">·</span><span>live view</span>
        <span class="right">thread 92be36ec · run ebb4bfbe</span>
      </div>
      <div class="detail-body" style="flex:1 1 auto;display:flex;flex-direction:column;min-height:0;padding-top:14px;gap:12px;">
        <div class="notice grey">
          <span class="ico">–</span>
          <span>You asked Nightly orb smoke run to stop; <b>the live runner received it</b> (recorded as by opencode@genlabs-managed-account.com).</span>
        </div>
        <div class="stop-card">
          <div class="stop-ico"><span class="glyph">–</span></div>
          <div>
            <div class="t1">Run stopped by opencode@genlabs-managed-account.com</div>
            <div class="t2">The cloud runner stopped at 00:53:04. 0 of 1 queued prompt was run and the transcript is kept for replay.</div>
          </div>
          <div class="who-chip">WHO<b>opencode@genlabs-managed-account.com</b></div>
        </div>
        <div class="transcript">
          <div class="msg user">
            <div class="when">00:52:28</div>
            <div>
              <div class="who"><span class="dot"></span> you</div>
              <div class="text">Use the bash tool to run exactly this command: <code>sleep 20; echo WATCHTOWER-LIVE-PROOF</code>. After it finishes, reply with the single word DONE.</div>
            </div>
          </div>
          <div class="msg tool">
            <div class="when">00:52:33</div>
            <div>
              <div class="who"><span class="dot"></span> tool · bash</div>
              <div class="tool-box">
                <div class="tb-head"><span class="tool-name">bash</span><span>Run the user's exact command</span><span class="status" style="color:var(--grey);">– cancelled</span></div>
                <div class="tb-body"><span class="prompt-char">$</span>sleep 20; echo WATCHTOWER-LIVE-PROOF</div>
              </div>
            </div>
          </div>
          <div class="event-row">
            <div class="when">00:53:04</div>
            <div>
              <div class="ev-kind"><span class="glyph">–</span> action · cancel</div>
              <div class="ev-text"><b>Run stopped by opencode@genlabs-managed-account.com</b> · hub delivered the stop to the live runner.</div>
              <div class="ev-meta"><code>delivered: true</code> · <code>run_id: ebb4bfbe</code> · <code>actor.credential: api_key</code> · recorded on the thread</div>
            </div>
          </div>
          <div class="msg system">
            <div class="when">00:53:04</div>
            <div>
              <div class="who"><span class="dot"></span> system</div>
              <div class="text" style="color:#AEB1C4;">Run ended with state <b style="color:#E9EAF3;">stopped</b>. Queued prompt p_5a5ca01316b946a6 was not sent.</div>
            </div>
          </div>
        </div>
      </div>
      ${keys([
        { k: 'p', l: 'prompt again', gold: true }, { k: 'x', l: 'stop run' }, { k: '↑/↓', l: 'scroll' }, { k: 'esc', l: 'back' }, { k: 'q', l: 'close' }
      ], 'stopped · thread kept · replay works without a live run')}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 7. Empty state                                                      */
  /* ------------------------------------------------------------------ */
  const screen7 = `
  <div class="screen" id="s7">
    <div class="starfield"></div>
    <div class="screen-inner">
      ${titlebar('opencode@genlabs-managed-account.com', 'api.genlabs.dev', 'Watchtower')}
      ${head('', 'live · updated just now')}
      <div class="tui-body">
        <div class="empty-wrap">
          <div class="empty-orbit two"></div>
          <div class="empty-orbit"></div>
          <div class="empty-star"><div class="empty-ring"></div>${STAR_SVG}</div>
          <div class="empty-title">Nothing is running right now.</div>
          <div class="empty-sub">Agents that are running, waiting on you, or finished and not yet read will appear here.</div>
          <div class="empty-chips">
            <span class="chip"><span class="glyph" style="color:#9EA1B5;">${LOCAL_ICON}</span> This machine · 0 active</span>
            <span class="chip gold"><span class="glyph">${CLOUD_ICON}</span> Cloud · 0 active</span>
            <span class="chip green"><span class="live-dot"></span> Watching local and cloud</span>
            <span class="chip">Signed in as opencode@genlabs-managed-account.com</span>
          </div>
          <div class="empty-note"><span class="k">enter</span> open <span class="foot-sep">·</span> new work shows up here on its own</div>
        </div>
      </div>
      ${keys([
        { k: 'enter', l: 'open', gold: true }, { k: '←↑↓→', l: 'move' }, { k: 'esc', l: 'exit' }, { k: 'q', l: 'close' }
      ])}
    </div>
  </div>`;

  /* ------------------------------------------------------------------ */
  /* 8. Narrow window / mobile                                           */
  /* ------------------------------------------------------------------ */
  const screen8 = `
  <div class="narrow-stage" id="s8">
    <div class="n-top"><span class="spark">${STAR_ICON}</span><span class="app">Star · Watchtower</span><span class="live"><span class="live-dot"></span> live</span></div>
    <div class="n-title">Watchtower</div>
    <div class="n-counts">
      <span class="n-pill blue">2 running</span>
      <span class="n-pill gold">2 waiting on you</span>
      <span class="n-pill green">1 to read</span>
      <span class="n-pill red">1 failed</span>
    </div>
    <div class="n-rule"></div>
    <div class="n-list">
      <div class="n-card state-waiting selected">
        <div class="n-head"><span class="glyph">○</span> WAITING ON YOU <span class="age">40s</span></div>
        <div class="n-name"><span class="t">Cloud release check</span><span class="tag cloud">cloud</span></div>
        <div class="n-line q"><span class="a">?</span><span>The bundle is built. I need a human to approve the upload…</span></div>
        <div class="n-meta"><span>genlabsai/deploy · deca-2.5-mini</span><span class="right">enter › open live view</span></div>
      </div>
      <div class="n-card state-waiting">
        <div class="n-head"><span class="glyph">○</span> WAITING ON YOU <span class="age">1m 20s</span></div>
        <div class="n-name"><span class="t">Approve release upload</span><span class="tag local">local</span></div>
        <div class="n-line q"><span class="a">?</span><span>Approve the release upload?</span></div>
        <div class="n-meta"><span>genlabsai/star · this machine</span><span class="right">enter › answer here</span></div>
      </div>
      <div class="n-card state-running">
        <div class="n-head"><span class="glyph">●</span> RUNNING <span class="age">1m 42s</span></div>
        <div class="n-name"><span class="t">Nightly orb smoke run</span><span class="tag cloud">cloud</span></div>
        <div class="n-line"><span class="a">›</span><span>bash · Run the user's exact command</span></div>
        <div class="n-strip"><i style="height:35%"></i><i style="height:50%"></i><i style="height:42%"></i><i style="height:60%"></i><i style="height:52%"></i><i class="hot" style="height:70%"></i><i class="hot" style="height:62%"></i><i style="height:78%"></i><i class="hot" style="height:70%"></i><i style="height:88%"></i><i class="hot" style="height:80%"></i><i style="height:72%"></i><i style="height:64%"></i><i style="height:56%"></i><i style="height:48%"></i><i style="height:42%"></i><i style="height:36%"></i><i style="height:30%"></i><i style="height:34%"></i><i style="height:26%"></i></div>
        <div class="n-meta"><span><span class="live-dot"></span> live · runner attached · 2 viewing</span><span class="right">deca-2.6-mini</span></div>
      </div>
      <div class="n-card state-done">
        <div class="n-head"><span class="glyph">✓</span> DONE <span class="unread">unread</span> <span class="age">ended 8m ago</span></div>
        <div class="n-name"><span class="t">Login page copy</span><span class="tag local">local</span></div>
        <div class="n-line"><span class="a">→</span><span>Copy updated and all 42 tests pass.</span></div>
        <div class="n-meta"><span>this machine · deca-2.6-mini</span></div>
      </div>
      <div class="n-card state-failed">
        <div class="n-head"><span class="glyph">✕</span> FAILED <span class="age">ended 22m ago</span></div>
        <div class="n-name"><span class="t">Migrate billing schema</span><span class="tag local">local</span></div>
        <div class="n-line"><span class="a">→</span><span>Migration failed: column invoice_id already exists</span></div>
        <div class="n-meta"><span>this machine · deca-2.5-mini</span></div>
      </div>
    </div>
    <div class="n-foot"><span class="k">↑↓</span> move <span class="k">enter</span> open <span class="k">esc</span> exit <span class="right">narrow window · 48 cols</span></div>
  </div>`;

  const SCREENS = [
    {
      id: 'main-canvas',
      num: '01',
      title: 'Main Watchtower screen',
      short: 'Every agent, local and cloud, on one canvas',
      caption: 'One canvas shows local and cloud agents. Colour says the state at a glance: blue is running, gold needs you, green is done and unread, red failed. Each card has a live activity strip and says where it lives.',
      html: screen1,
      width: 1440, height: 900
    },
    {
      id: 'cloud-card-detail',
      num: '02',
      title: 'Cloud card detail',
      short: 'What the cloud card knows before you open the thread',
      caption: 'Opening a cloud card shows where it runs: cloud, model, thread, run, runner attached, viewers and queue. Enter opens the live thread; p sends a prompt; x stops the run.',
      html: screen2,
      width: 1440, height: 900
    },
    {
      id: 'live-thread',
      num: '03',
      title: 'Live cloud thread with streaming and replay',
      short: 'Streaming output, tool calls and replay in one view',
      caption: 'The cloud thread streams live from the hub. You see the prompt, the tool call, its output and the answer as it arrives. The replay bar shows which update you are on and gives back the earlier stream.',
      html: screen3,
      width: 1440, height: 900
    },
    {
      id: 'pending-question',
      num: '04',
      title: 'Pending question with the inline answer box',
      short: 'Answer a waiting cloud agent without leaving Watchtower',
      caption: 'When a cloud agent asks a question, the card turns gold and the question opens right above the transcript. Pick an option, add a note, and press enter. The answer posts to the hub and records who sent it.',
      html: screen4,
      width: 1440, height: 900
    },
    {
      id: 'queued-prompt',
      num: '05',
      title: 'Typing a prompt while the agent is busy',
      short: 'The prompt queues and runs after the active run',
      caption: 'Press p to type a prompt while the agent works. The hub queues it at position 1, and the view shows the queued prompt, who sent it and when it will run.',
      html: screen5,
      width: 1440, height: 900
    },
    {
      id: 'stopped',
      num: '06',
      title: 'Cancel and stopped state with attribution',
      short: 'Who stopped the run, and what the hub did with it',
      caption: 'Pressing x asks the hub to stop the run. The view says plainly whether the live runner received it, shows who asked, and keeps the transcript for replay.',
      html: screen6,
      width: 1440, height: 900
    },
    {
      id: 'empty',
      num: '07',
      title: 'Quiet empty state',
      short: 'When nothing is running here or in the cloud',
      caption: 'With no agents running, Watchtower stays calm and quiet: the star, one line that says nothing is running, and what will appear here.',
      html: screen7,
      width: 1440, height: 900
    },
    {
      id: 'narrow',
      num: '08',
      title: 'Narrow window / mobile view',
      short: 'The same screen stacked for a small window',
      caption: 'In a narrow window the canvas becomes one readable stack. The same colours, the same live activity strip, and the same waiting states stay clear on a small screen.',
      html: screen8,
      width: 480, height: 900
    }
  ];

  window.WATCHTOWER_SCREENS = SCREENS;
})();
