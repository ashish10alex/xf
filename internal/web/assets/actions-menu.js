// The Actions pane's right-click menu, on an action and its details or on
// a row of the declarations table. Each item does what its key does there.
// There is no Run: r runs every action the pane lists, not the one clicked.

import { S, absPath, clickAction, copy, copySQL, copyTarget, hooks, noTable, openDepGraph, openInEditor, openTable, say, tablesSite } from './state.js';
import { showMenu } from './ctx-menu.js';

// whenShown is f once a is what the panes show: the scratch box, the
// editor and the compiled SQL work on that, and a right-click on another
// row has only just asked for it.
const whenShown = (a, f) => () => {
  if (S.sel === a.id && S.view && S.view.id === a.id) f();
  else say(a.id + ' isn\'t loaded yet: try again');
};

const titled = (s) => s.replace(/(^|\s)\S/g, (c) => c.toUpperCase());

// actionMenu selects the action a and shows its menu at xy (client px).
// opts.detail is the line of its details clicked ({label, value, dry}),
// opts.selection the text selected under the pointer, and opts.first
// items to go before the others.
export function actionMenu(a, xy, opts = {}) {
  if (a.id !== S.sel) clickAction(a.id);
  const { detail, selection, first = [] } = opts;
  // An incremental table's dry runs are labelled "full" and
  // "incremental", which alone would read as the SQL.
  const what = detail && (detail.dry ? 'dry run' : detail.label);
  const noFile = a.file ? '' : 'no file in this project';
  const remote = hooks.remoteSite && hooks.remoteSite();
  const shown = S.view && S.view.id === a.id ? S.view : null;
  const noSQL = shown && !(shown.sql && !shown.sql.empty && shown.sql.plain && shown.sql.plain.length);

  const open = [
    ...first,
    { label: 'Open in ' + tablesSite(), key: 'u', off: a.consoleUrl ? '' : noTable(a.kind), run: () => openTable(a) },
    ...(S.caps.open && a.file ? [{ label: 'Open in Editor', key: 'o', run: whenShown(a, openInEditor) }] : []),
    ...(a.file && remote && hooks.openFileInRemote ? [{ label: 'Open on ' + remote, run: () => hooks.openFileInRemote(a.file) }] : []),
    { label: 'Dependency Graph', key: 'M', run: () => openDepGraph(a.id) },
    ...(S.caps.scratch && !a.external ? [{ label: 'New Scratch Query…', key: 's', run: whenShown(a, () => hooks.askNew()) }] : []),
  ];

  const here = [
    ...(selection ? [{ label: 'Copy Selection', run: () => copy(selection, 'copied the selection') }] : []),
    ...(detail && detail.value ? [{ label: 'Copy ' + titled(what), run: () => copy(detail.value.replace(/^✗ /, ''), 'copied the ' + what) }] : []),
  ];

  const names = [
    { label: 'Copy Full Name', key: 'y', run: () => copyTarget(a) },
    ...(a.name ? [{ label: 'Copy Model Name', run: () => copy(a.name, 'copied ' + a.name) }] : []),
    ...(a.external ? [] : [{ label: 'Copy Compiled SQL', off: noSQL ? 'no SQL' : '', run: whenShown(a, copySQL) }]),
    '-',
    { label: 'Copy Relative Path', key: 'Y', off: noFile, run: () => copy(a.file, 'copied ' + a.file) },
    { label: 'Copy Absolute Path', off: noFile, run: () => { const abs = absPath(a.file); copy(abs, 'copied ' + abs); } },
  ];

  showMenu([...open, '-', ...(here.length ? [...here, '-'] : []), ...names], xy);
}

// ---- the mouse ----

const selected = () => { const s = window.getSelection && window.getSelection(); return s ? String(s) : ''; };
let pressed = ''; // the text selected as the mouse went down

export function notePress() { pressed = selected(); }

// openActionMenu is the contextmenu event on a. Shift+right-click gives
// the browser's own menu, as in the source pane, file tree and search.
// A selection right-clicked stays, to copy; the word a Mac's browser
// selects under a right-click goes.
export function openActionMenu(e, a, opts = {}) {
  if (e.shiftKey) return;
  e.preventDefault();
  e.stopPropagation();
  const now = selected();
  const selection = now && now === pressed && e.currentTarget.contains(window.getSelection().anchorNode) ? now : '';
  if (now && now !== pressed) window.getSelection().removeAllRanges();
  actionMenu(a, { x: e.clientX, y: e.clientY }, { ...opts, selection });
}
