const $ = id => document.getElementById(id), el = (tag, props = {}, ...inside) => { const e = Object.assign(document.createElement(tag), props); e.append(...inside); return e; };
const inputs = []; // {module, field, input, row}
let version = DATA.version, saved = '';
const say = (text, kind = '') => { $('state').textContent = text; $('state').className = kind; };

// show: a value as text; pairs and lists have one on each line
const show = (kind, value) => value == null ? '' : kind === 'list' ? value.join('\n') : kind === 'words' ? Object.entries(value).map(p => p.join(' = ')).join('\n') : String(value);
const lines = text => text.split('\n').map(l => l.trim()).filter(Boolean);
function read(kind, text) {
  if (kind === 'number') { const n = Number(text); if (!Number.isFinite(n)) throw new Error('write a number'); return n; }
  if (kind === 'bool') return text === 'true';
  if (kind === 'list') return lines(text);
  if (kind === 'words') return Object.fromEntries(lines(text).map(l => { const at = l.indexOf(' = '); if (at < 1) throw new Error('write each line like: Save = OK'); return [l.slice(0, at).trim(), l.slice(at + 3).trim()]; }));
  return text;
}
const hints = { time: '24h, 30m', list: 'one on each line', words: 'Save = OK' };

function control(f, id) {
  const now = f.set ? show(f.kind, f.value) : '';
  if (f.kind === 'bool') {
    const e = el('select', { id }, new Option(`not set${f.code ? ' (true in main.go)' : ''}`, ''), new Option('true', 'true'), new Option('false', 'false'));
    e.value = now; return e;
  }
  if (f.choices) {
    const names = now && !f.choices.includes(now) ? [now, ...f.choices] : f.choices;
    const e = el('select', { id }, new Option(`not set${f.code ? ` (${f.code} in main.go)` : ''}`, ''), ...names.map(n => new Option(n, n)));
    e.value = now; return e;
  }
  const many = f.kind === 'list' || f.kind === 'words' || f.name === 'CSS', e = el(many ? 'textarea' : 'input', { id, placeholder: show(f.kind, f.code) || hints[f.kind] || '' });
  if (many) e.rows = Math.min(8, Math.max(2, now.split('\n').length)); else if (f.kind === 'number') e.inputMode = 'decimal';
  e.value = now; return e;
}

for (const m of DATA.modules) {
  const box = el('section', { id: 'm-' + m.name }, el('h2', { textContent: m.name }));
  box.setAttribute('part', m.name.replace(/[^\w-]/g, '-'));
  for (const f of m.fields) {
    const id = `${m.name}.${f.name}`, input = control(f, id), note = el('p', { id: id + '.note' });
    if (f.code != null) note.append(el('b', { textContent: 'from main.go' }), f.note ? ' · ' : '');
    note.append(f.note);
    if (f.online != null) note.append(el('b', { textContent: ` · online: ${show(f.kind, f.online)}` }));
    input.setAttribute('aria-describedby', note.id);
    const row = el('div', { className: 'row' }, el('label', { htmlFor: id, textContent: f.name }), input, note);
    inputs.push({ module: m.name, field: f, input, row, box, was: input.value });
    input.oninput = check; box.append(row);
  }
  if (m.go) box.append(el('p', { className: 'else', textContent: 'In main.go: ' + m.go.join(', ') }));
  if (m.secret) box.append(el('p', { className: 'else', textContent: 'Secret, in .env: ' + m.secret.join(', ') }));
  $('list').append(box);
  $('modules').append(el('a', { href: '#m-' + m.name }, m.name + ' ', el('small')));
}

// values: what goes in the file; a text that did not change keeps its old value, also when the page can not show it well
function values() {
  const out = {};
  for (const { module, field, input, was } of inputs) {
    if (input.value.trim() === '' && !(field.set && input.value === was)) continue;
    try { (out[module] ||= {})[field.name] = field.set && input.value === was ? field.value : read(field.kind, input.value); } catch (error) { input.focus(); throw new Error(`${module}, ${field.name}: ${error.message}`); }
  }
  return out;
}
const now = () => JSON.stringify(inputs.map(i => i.input.value));
function check() {
  for (const i of inputs) i.row.classList.toggle('set', i.input.value.trim() !== '');
  for (const [n, a] of [...$('modules').children].entries()) a.lastChild.textContent = inputs.filter(i => i.module === DATA.modules[n].name && i.input.value.trim() !== '').length || '';
  $('save').disabled = now() === saved;
  if (now() !== saved) say('Not saved yet');
  else say('');
  $('old').hidden = version === DATA.started;
}
$('save').onclick = async () => {
  try {
    const body = values(), r = await fetch(location.pathname, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ version, values: body }) }), data = await r.json();
    if (!r.ok) throw new Error(data.error);
    version = data.version; saved = now();
    for (const i of inputs) { const v = body[i.module]?.[i.field.name]; i.field.set = v !== undefined; i.field.value = v; i.was = i.input.value; }
    check(); say('Saved', 'good');
  } catch (error) { say(error.message, 'bad'); }
};
$('find').oninput = () => {
  const find = $('find').value.trim().toLowerCase();
  for (const i of inputs) i.row.hidden = !`${i.module} ${i.field.name} ${i.field.note}`.toLowerCase().includes(find);
  for (const box of $('list').children) box.hidden = find !== '' && !box.querySelector('.row:not([hidden])');
  $('none').hidden = [...$('list').children].some(b => !b.hidden);
};
addEventListener('keydown', e => { if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') { e.preventDefault(); if (!$('save').disabled) $('save').click(); } });
addEventListener('beforeunload', e => { if (now() !== saved) e.preventDefault(); });
saved = now(); check();
