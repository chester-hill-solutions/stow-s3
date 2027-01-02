// Save a public fixture, close the WASM runtime and reload from IndexedDB.
// The workspace archive was produced separately by the native Stow CLI.
// The files below are embedded so this page can run from a local file.
(() => {
  const example = [
  [
    "draft.txt",
    "text/plain",
    "SGkgU2FtLApDYW4gd2UgbW92ZSBsdW5jaCB0bw=="
  ],
  [
    "session.json",
    "application/json",
    "ewogICJleGFtcGxlIjogdHJ1ZSwKICAicmVxdWVzdCI6ICJBc2sgU2FtIGlmIHdlIGNhbiBtb3ZlIGx1bmNoIHRvIEZyaWRheSBhdCBub29uLiBEcmFmdCBvbmx5LiIsCiAgInJlY2lwaWVudCI6ICJTYW0iLAogICJuZXdfdGltZSI6ICJGcmlkYXkgYXQgbm9vbiIsCiAgInN0YXR1cyI6ICJkcmFmdCBpbiBwcm9ncmVzcyIKfQo="
  ],
  [
    "permissions.json",
    "application/json",
    "ewogICJleGFtcGxlIjogdHJ1ZSwKICAiZWZmZWN0X29uX2ltcG9ydCI6ICJyZWNvcmQgb25seSIsCiAgImRlY2lzaW9ucyI6IFsKICAgIHsKICAgICAgImFjdGlvbiI6ICJTYXZlIGRyYWZ0IiwKICAgICAgImRlY2lzaW9uIjogImFsbG93IgogICAgfSwKICAgIHsKICAgICAgImFjdGlvbiI6ICJTZW5kIGVtYWlsIiwKICAgICAgImRlY2lzaW9uIjogImRlbnkiCiAgICB9CiAgXQp9Cg=="
  ],
  [
    "budget.csv",
    "text/csv",
    "ZXZlbnQsY3VycmVuY3ksY2hhbmdlX2NlbnRzLGJhbGFuY2VfY2VudHMsZXhhbXBsZQphbGxvY2F0aW9uLFVTRCwxMDAsMTAwLHRydWUKZHJhZnQsVVNELC0yLDk4LHRydWUK"
  ],
  [
    "checkpoint.tar.gz",
    "application/gzip",
    "H4sIAAAAAAAAA+1YzW7jNhDW2U8h6Kxk+SdSctFD0UXRe9pLF4ExJIeJNrakSnQSN/C7l6KTrteJt1gkdbFYfYAtajgccsT5OCOtoKkdDv7849A2yX8DEiAJiVfy/MopY0/tnZwSwUWSkuQEWA8e+oSQ5PvEQ+bafgV+cYv9ULdNNmd59hQU2fwh6/p6Bf1modfmBoMksz04P2R5FiWhNf/wJLvMs1Z/RBOFD9nzITe4CbcrqJfv9NpeoT83w22Qd7BZtmBDn6uXOLx7rjHUf2E2r6rQugZWyFGVM1dIU1FgnBNhHSrkmqAtaekMYUpprKgyEhxWvORWFYajqqTWIISAYNW0jcfGL/ymC9Yzj/f+XbeEuvkhNdfQD+h/XHt3Vmbb/F/cibJzf++PebOvsHOGlXvOWCKkFo4xLCuiiDLWaQeUKqaBCiYZcME5d8EdV6IhqAohHZHUEYKo5Zs602G/qocxHIZ4Lhzz6QW9R9eo2vONIZKCGq2UMohQFs6V2jDiCk4dp1xQobmSrnBK0xKAlFZUrih4CQa4om/q24BxwV/060Bn5xMtiz2ftCQStKLUWO10RbUwIuwQxXFXHAVQlUFrNauUYIQYKSQVlhUcpFDWfd1+BV7dtf1N3VwtbN0HfrX9kz/Bzj5z69ET0y2gMNISY4QrCVVc80o7WYHLdpaGDgwuovLdsLAlq4wqtNTOKRc0jZbS6EpXUoKiZlxrj+Bx1GeEyTPKzjj9jbA5KeeUnyvKCyb/CHrjQ9yRvwN/vVvjUSavWhta4fG8JalDAOzPfYR3L039agoeTv1lery0hFcz5XAJxyP5pelfHdTby+02mfAN4dOpt8fS09Z/hAp+UP9RJeRU/50CeBtSUG7WfY+N2eQh8TRXuDBBOOQaltCYpzu8h1W3xBksl60BH06V/PeL9zklJP58v8ZZPGyj+IzlVbkTJhO+Cf7/kymTE/OfcHHIf0nVxP9T4Nc6vYBVPvsZmvQO01V7i+ly3Zjr1LfJhO+J/4fl6sn4zzk94D9nbPr+c5rvP7M0zR5TezZPx4SdR5FzaPyibRb1qmt7H/qyHk3b27RtlpssKlk0dYyX0PthlgYEcxEZmLFCGEddQDhSYm6JgwI+DRz7x3riLos92/yoEWxsivGF90UjFpvNo43wfznbTlXHV/N//10xSZLkZPxn6pD/jPMp//+v/O/xzzUOkfY/DTdjjZDWbqwQDDSfVwnpL31tYZOCT5s2hE/6fuR6PCXOs0dbpu5qbKK1YGknbfBu4esVjsLPTez6w7749RDJHQ3WTdr17VUfojSb+D1hwoQJr8XfmVCA4QAeAAA="
  ]
];
  async function reopen(step = () => {}) {
    const database = `stow-example-${crypto.randomUUID()}`;
    const bucket = "draft-demo";
    const batch = example.map(([key, type]) => ({
      type: "put", bucket, key, data: data(key),
      options: {contentType: type, metadata: {example: "mail"}}
    }));
    try {
      step("write");
      await window.withStow(database, async store => {
        await store.createBucket(bucket);
        await store.writeBatch(batch);
      });
      step("read");
      return await window.withStow(database, async store => {
        const files = [];
        for (const {key, data, options} of batch) {
          const saved = await store.getObject(bucket, key);
          if (saved.data?.length !== data.length || !data.every((byte, i) => saved.data[i] === byte)
              || saved.contentType !== options.contentType || saved.metadata?.example !== "mail") {
            throw new Error(`Restored sample differs: ${key}`);
          }
          files.push([key, new Blob([saved.data], {type: saved.contentType})]);
        }
        return files;
      });
    } finally {
      await new Promise((resolve, reject) => {
        const remove = indexedDB.deleteDatabase(database);
        remove.onsuccess = resolve;
        remove.onerror = remove.onblocked = reject;
      });
    }
  }

  function data(key) {
    const encoded = example.find(entry => entry[0] === key)[2];
    return Uint8Array.from(atob(encoded), c => c.charCodeAt(0));
  }
  const record = key => new TextDecoder().decode(data(key));
  async function inspect() {
    const bytes = data('checkpoint.tar.gz');
    const digest = new Uint8Array(await crypto.subtle.digest('SHA-256',bytes));
    if (Array.from(digest,b=>b.toString(16).padStart(2,'0')).join('') !== 'f6b5b79cad2b2045a8f1f8451c66daac07b3f0a59cbb0e696ec7d9cb3dd26c94') throw Error('Sample changed');
    const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream('gzip'));
    const raw = new Uint8Array(await new Response(stream).arrayBuffer());
    const text = (at,size) => new TextDecoder().decode(raw.subarray(at,at+size)).split('\0')[0];
    const files = new Map();
    for(let i=0; i<raw.length && raw[i];){
      const size = parseInt(text(i+124,12),8);
      files.set(text(i,100),text(i+512,size));
      i+=512*(1+Math.ceil(size/512));
    }
    return {
      draft: files.get('files/mail/draft.txt'),
      session: JSON.parse(files.get('files/mail/session.json'))
    };
  }
  window.draftDemo = {reopen, record, inspect};
})();

(() => {
  const $ = selector => document.querySelector(selector);
  const lab = $('#demo'), disk = $('.disk'), cue = $('#cue'), start = $('#try');
  const targets = [...document.querySelectorAll('.target')];
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  const money = cents => '$' + (cents / 100).toFixed(2);
  const {inspect, record, reopen} = window.draftDemo;
  const wait = ms => new Promise(resolve => setTimeout(resolve, reduced.matches ? 0 : ms));
  let run, drag, busy = false;
  const scene = () => lab.dataset.scene;

  const story = $('#story'), initial = story.textContent, firstCue = cue.textContent;
  function show(name, message) {
    lab.dataset.scene = name;
    $('.ejected').hidden = name !== 'stop';
    const source = name === 'mac' || name === 'stop';
    $('.source-device').hidden = $('.interrupt').hidden = $('#begin').hidden = !source;
    $('.handoff').hidden = name !== 'choose';
    $('.receiver').hidden = source || name === 'choose';
    $('#replay').hidden = source;
    story.textContent = source ? initial : name === 'choose'
      ? 'Stow saved the draft and your instructions. Where would you like to pick up?'
      : 'The same unfinished sentence is here. Your instructions came with it, so you can finish without asking again.';
    cue.textContent = message;
  }
  function focusStage(el) {
    el.focus({preventScroll:true});
    lab.scrollIntoView({block:'nearest',behavior:reduced.matches?'instant':'smooth'});
  }
  function choose() {
    show('choose','Tap a device or drag the disk.');
    focusStage(disk);
  }
  async function interrupt() {
    if (scene() !== 'mac' || busy) return;
    centerScreen();
    show('stop','Agent stopped. Your draft is safe.');
    lab.scrollIntoView({block:'nearest'});
    await wait(580);
    choose();
  }
  function reset() {
    if (busy || scene() === 'stop') return;
    cancelDrag();
    show('mac',firstCue);
    focusStage($('.interrupt'));
  }
  const stage = $('.stage');
  stage.onpointermove = event => {
    if (reduced.matches || event.pointerType !== 'mouse' || scene() !== 'mac') return;
    const box = stage.getBoundingClientRect();
    stage.style.setProperty('--ry', ((event.clientX - box.left) / box.width - .5) * 10 + 'deg');
    stage.style.setProperty('--rx', (.5 - (event.clientY - box.top) / box.height) * 8 + 'deg');
  };
  stage.onpointerleave = centerScreen;
  function centerScreen() {
    stage.style.removeProperty('--ry');
    stage.style.removeProperty('--rx');
  }
  $('.interrupt').onclick = interrupt;
  start.onclick = interrupt;
  $('#replay').onclick = reset;
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && drag) cancelDrag();
    if (e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'c'
      && scene() === 'mac' && !window.getSelection().toString() && !e.repeat
      && lab.getBoundingClientRect().bottom > 0 && lab.getBoundingClientRect().top < innerHeight
      && !e.target.closest('input,textarea,[contenteditable],video')) {
      e.preventDefault();
      interrupt();
    }
  });

  function hit(event) {
    return targets.find(button => {
      const r = button.getBoundingClientRect();
      return event.clientX >= r.left && event.clientX <= r.right && event.clientY >= r.top && event.clientY <= r.bottom;
    });
  }
  function cancelDrag() {
    if (!drag) return;
    if (disk.hasPointerCapture(drag.id)) disk.releasePointerCapture(drag.id);
    drag = null;
    disk.style.transform = '';
    disk.classList.remove('drag');
    targets.forEach(el => el.classList.remove('over'));
  }
  disk.onpointerdown = e => {
    if (busy || drag || !e.isPrimary || e.button !== 0) return;
    disk.setPointerCapture(e.pointerId);
    drag = {id:e.pointerId, x:e.clientX, y:e.clientY, moved:false};
  };
  disk.onpointermove = e => {
    if (drag?.id !== e.pointerId) return;
    const x = e.clientX - drag.x, y = e.clientY - drag.y;
    if (!drag.moved && Math.hypot(x,y) < 5) return;
    drag.moved = true;
    disk.classList.add('drag');
    disk.style.transform = `translate(${x}px, ${y}px)`;
    const destination = hit(e);
    targets.forEach(el => el.classList.toggle('over', el === destination));
  };
  disk.onlostpointercapture = disk.onpointercancel = e => {
    if (drag?.id === e.pointerId) cancelDrag();
  };
  disk.onpointerup = e => {
    if (drag?.id !== e.pointerId) return;
    const {moved} = drag;
    const target = moved && hit(e);
    const from = disk.getBoundingClientRect();
    cancelDrag();
    if (target) receive(target, from);
    else if (moved) cue.textContent = 'Drop on the phone or laptop, or tap one.';
    else targets[0].focus({preventScroll:true});
  };
  disk.onclick = e => {
    if (!e.detail && !busy) targets[0].focus({preventScroll:true});
  };

  async function receive(button, from = disk.getBoundingClientRect()) {
    if (busy || scene() !== 'choose') return;
    busy = true;
    const to = button.dataset.to;
    const device = to === 'phone' ? 'phone' : 'laptop';
    const dest = button.querySelector('img').getBoundingClientRect();
    const home = disk.getBoundingClientRect();
    const offset = r => `translate(${r.left+r.width/2-home.left-home.width/2}px,${r.top+r.height/2-home.top-home.height/2}px)`;
    const fly = reduced.matches ? null : disk.animate([
      {transform:offset(from)}, {transform:offset(dest)+' scale(.17)',opacity:0}
    ],{duration:330,easing:'ease-in',fill:'forwards'});
    try {
      [run] = await Promise.all([inspect(), fly?.finished]);
      $('.device img').src = button.querySelector('img').src;
      $('#envelope').textContent = `To: ${run.session.recipient}`;
      $('#body').textContent = run.draft;
      $('#instruction').textContent = run.session.request;
      $('#ending').textContent = '';
      $('.receiver').classList.remove('complete');
      $('#finish').hidden = false;
      $('#keep').hidden = true;
      show(to,`Draft reopened on ${device}`);
      focusStage($('#finish'));
    } catch {
      cue.textContent = 'This browser couldn’t open the draft. Use Saved files below, or try Chrome over HTTPS.';
    } finally {
      fly?.cancel();
      busy = false;
    }
  }
  targets.forEach(btn => btn.onclick = () => receive(btn));
  $('#finish').onclick = () => {
    const ending = ` ${run.session.new_time}?`;
    $('#ending').textContent = ending;
    $('.receiver').classList.add('complete');
    $('#finish').hidden = true;
    $('#keep').href = 'data:text/plain;charset=utf-8,' + encodeURIComponent(run.draft + ending + '\n');
    $('#keep').hidden = false;
    story.textContent = 'You finished the email on another device. Stow saved the draft and the context you needed to keep going.';
    cue.textContent = `Draft finished · Added “${ending.trim()}”`;
    focusStage($('#keep'));
  };

  const decisions = JSON.parse(record('permissions.json')).decisions;
  for (const {action,decision} of decisions) {
    const row = document.createElement('div');
    const term = document.createElement('dt'), value = document.createElement('dd');
    term.textContent = action;
    value.textContent = decision;
    if (decision === 'deny') value.dataset.denied = '';
    row.append(term,value);
    $('.decisions').append(row);
  }
  $('#request').textContent = JSON.parse(record('session.json')).request;
  $('#draft .sheet-copy').textContent = record('draft.txt');
  const budgetRows = record('budget.csv').trim().split(/\r?\n/).map(row => row.split(','));
  const balanceColumn = budgetRows[0].indexOf('balance_cents');
  if (balanceColumn < 0) throw new Error('budget.csv is missing balance_cents');
  const budget = budgetRows.slice(1).map(row => Number(row[balanceColumn]));
  if (!budget.length || !budget.every(Number.isFinite)) throw new Error('budget.csv has invalid balance_cents');
  const spent = budget[0] - budget.at(-1);
  $('#allocated').textContent = money(budget[0]);
  $('#used').textContent = money(spent);
  $('#remaining').textContent = `${money(budget.at(-1))} left`;
  $('.meter i').style.width = `${budget[0] > 0 ? Math.max(0, Math.min(100, 100*spent/budget[0])) : 0}%`;
  $('.files').onclick = e => {
    const button = e.target.closest('button');
    if (!button) return;
    for (const item of document.querySelectorAll('.files button')) {
      item.setAttribute('aria-pressed',String(item === button));
      document.getElementById(item.dataset.page).hidden = item !== button;
    }
    if (innerWidth <= 800) $('.stack').scrollIntoView({block:'nearest',behavior:reduced.matches?'instant':'smooth'});
  };

  // Load the native browser build only when the visitor requests a storage test.
  async function loadRuntime() {
    if (window.withStow) return;
    const script = document.createElement('script');
    script.src = '/assets/stow-browser.js';
    await new Promise((resolve,reject) => {
      script.onload = resolve;
      script.onerror = reject;
      document.head.append(script);
    });
  }
  if (!$('#cycle')) return;
  const slots = ['Draft','Request','Rules','Cost','Archive'].map(name => {
    const item = document.createElement('span');
    item.textContent = name;
    $('.slots').append(item);
    return item;
  });
  const cycle = $('#cycle'), result = $('#local-result');
  cycle.onclick = async () => {
    if (cycle.getAttribute('aria-disabled') === 'true') return;
    cycle.setAttribute('aria-disabled','true');
    cycle.textContent = 'Testing…';
    result.textContent = 'Loading Stow…';
    $('#counter').textContent = '0 / 5';
    slots.forEach(slot => slot.classList.remove('checked'));
    try {
      await loadRuntime();
      const files = await reopen(phase => {
        if (phase === 'write') result.textContent = 'Writing five files to IndexedDB…';
        if (phase === 'read') result.textContent = 'First runtime closed. Reading with a new one…';
      });
      result.textContent = 'Reopened. Here are the matches:';
      for (const [i] of files.entries()) {
        slots[i].classList.add('checked');
        $('#counter').textContent = `${i+1} / 5`;
        await wait(155);
      }
      result.textContent = 'All five files matched, including types and metadata. Temporary database removed.';
    } catch (error) {
      result.textContent = error.name === 'CompileError' && /content security policy/i.test(error.message)
        ? 'This preview blocks WebAssembly. Open this page over HTTPS or localhost in a current browser to run the storage test.'
        : 'Test incomplete. Check browser storage and WebAssembly support, or open the evidence for the original files.';
    } finally {
      cycle.removeAttribute('aria-disabled');
      cycle.textContent = 'Run test again';
    }
  };
})();
