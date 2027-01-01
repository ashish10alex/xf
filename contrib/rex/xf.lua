-- xf in a Rex block: the models a branch changes, who downstream reads what
-- they drop or retype, what they scan, and whether xf check would pass. Other
-- panes read it with `rex block call` (see README.md).
--
-- Rex loads this as a block plugin. In ~/.config/rex/init.lua:
--
--   package.path = "/path/to/xf/contrib/rex/?.lua;" .. package.path
--   rex.plugin{ name = "xf", module = "xf" }
--
-- Rex doesn't document rex.block_type and rex.tui yet. What is used here was
-- tried against Rex Server 1.1.0-preview.2.

local GIB = 1024 ^ 3
local TERMINAL = "com.superlogical.terminal"
local PROJECT_FILES = { "workflow_settings.yaml", "dataform.json", "dbt_project.yml" }

local style = {
  dim = rex.tui.style{ dim = true },
  bold = rex.tui.style{ bold = true },
  red = rex.tui.style{ fg = "red" },
  yellow = rex.tui.style{ fg = "yellow" },
  green = rex.tui.style{ fg = "green" },
  cyan = rex.tui.style{ fg = "cyan" },
  heading = rex.tui.style{ fg = "cyan", bold = true },
  marked = rex.tui.style{ reverse = true },
  BLOCK = rex.tui.style{ fg = "red", bold = true },
  WARN = rex.tui.style{ fg = "yellow", bold = true },
  PASS = rex.tui.style{ fg = "green", bold = true },
  ERROR = rex.tui.style{ fg = "red", bold = true },
}

-- badge is a gate's status as a filled label.
local badge = {
  BLOCK = rex.tui.style{ fg = "red", bold = true, reverse = true },
  WARN = rex.tui.style{ fg = "yellow", bold = true, reverse = true },
  PASS = rex.tui.style{ fg = "green", bold = true, reverse = true },
}

-- Severities in the order --fail-on compares them.
local RANK = { low = 0, unknown = 1, warning = 2, critical = 3 }

-- COMMANDS are the xf commands behind the option show, by its value.
local COMMANDS = { all = "check", impact = "impact", cost = "cost" }

-- shows says whether the block checks part: impact or cost.
local function shows(self, part)
  local show = self.options.show or "all"
  return show == "all" or show == part
end

-- ---------------------------------------------------------------------------
-- xf's report

local function bytes(n)
  if not n then
    return "-"
  end
  local sign = n < 0 and "-" or ""
  n = math.abs(n)
  for _, unit in ipairs{ { "TiB", 1024 ^ 4 }, { "GiB", GIB }, { "MiB", 1024 ^ 2 }, { "KiB", 1024 } } do
    if n >= unit[2] then
      return ("%s%.2f %s"):format(sign, n / unit[2], unit[1])
    end
  end
  return ("%s%d B"):format(sign, n)
end

local function change(n)
  if not n then
    return "-"
  end
  return (n > 0 and "+" or "") .. bytes(n)
end

local function plural(n, one, many)
  return ("%d %s"):format(n, n == 1 and one or many or one .. "s")
end

local function short(name)
  return name:match("[^.]+$") or name
end

-- parent is the project and dataset of a table's full name, or nil.
local function parent(name)
  return name:match("^(.+)%.[^.]+$")
end

-- consumer names someone who queries a table outside the project, such as a
-- dashboard or an analyst, and says how much, in the words xf check uses.
local function consumer(c)
  local who = c.asset or c.user
  local label = c.tool and who and ("%s (%s)"):format(c.tool, who) or c.tool or who or "external query"
  local note = {}
  if (c.queries or 0) > 0 then
    note[1] = ("%d %s"):format(c.queries, c.queries == 1 and "query" or "queries")
      .. ((c.days or 0) > 0 and (" in %d days"):format(c.days) or "")
  end
  if c.lastSeen then
    note[#note + 1] = "last on " .. c.lastSeen:sub(1, 10)
  end
  return label, table.concat(note, ", ")
end

-- downstream is who reads what a table drops, retypes or deletes, each reader
-- once with the columns it reads. Actions reading a new table have no columns.
local function downstream(t)
  local out, seen = {}, {}
  local function add(r, column)
    local d = seen[r.table]
    if not d then
      d = { name = r.displayName or r.table, file = r.filePath, columns = {}, changed_on_branch = r.changedOnBranch or false }
      if r.consumer then
        d.external = true
        d.name, d.usage = consumer(r.consumer)
      end
      seen[r.table] = d
      out[#out + 1] = d
    end
    -- One reader comes once for each of its columns that uses this one.
    if column and not d.columns[column] then
      d.columns[column] = true
      d.columns[#d.columns + 1] = column
    end
  end
  for _, r in ipairs(t.readers or {}) do
    add(r)
  end
  for _, c in ipairs(t.columns or {}) do
    for _, r in ipairs(c.readers or {}) do
      add(r, c.column)
    end
  end
  for _, name in ipairs(t.readBy or {}) do
    add({ table = name, changedOnBranch = true })
  end
  for _, d in ipairs(out) do
    local columns = {}
    for i, column in ipairs(d.columns) do
      columns[i] = column
    end
    d.columns = rex.json.array(columns)
  end
  return out
end

local function describe(c)
  local ch = c.change
  if ch.from and ch.to then
    return ("%s %s: %s -> %s"):format(ch.kind, c.column, ch.from, ch.to)
  end
  return ("%s %s"):format(ch.kind, c.column)
end

-- models turns the report of `xf check --json` into one row per changed
-- action, the ones that need a look first. A model is BLOCK when its columns
-- alone trip --fail-on; a cost gate is the branch's, not one model's.
local function models(report, fail_on)
  local by_name, out = {}, {}
  local function row(name, file, kind)
    local m = by_name[name]
    if not m then
      m = { name = name, file = file, type = kind, state = "changed", status = "PASS", reasons = {}, changes = {}, columns = {}, added = {}, downstream = {} }
      by_name[name] = m
      out[#out + 1] = m
    end
    return m
  end
  local function flag(m, status, reason)
    if m.status ~= "BLOCK" then
      m.status = status
    end
    m.reasons[#m.reasons + 1] = reason
  end

  local impact = report.impact or {}
  for _, list in ipairs{ impact.atRisk or {}, impact.new or {}, impact.safe or {} } do
    for _, t in ipairs(list) do
      local m = row(t.table, t.fileName, t.type)
      m.state = t.deleted and "deleted" or t.new and "new" or "changed"
      m.severity = t.severity
      m.added = t.added or {}
      m.downstream = downstream(t)
      for _, c in ipairs(t.columns or {}) do
        m.changes[#m.changes + 1] = describe(c)
        m.columns[#m.columns + 1] = { name = c.column, kind = c.change.kind, from = c.change.from, to = c.change.to }
        if c.readersError then
          m.readers_error = c.readersError
        end
      end
      m.readers_error = m.readers_error or t.readersError
      local rank = RANK[t.severity or "low"] or RANK.unknown
      if rank > RANK.low then
        local blocks = RANK[fail_on] and rank >= RANK[fail_on]
        flag(m, blocks and "BLOCK" or "WARN", ("%s column impact"):format(t.severity))
      end
    end
  end
  for _, u in ipairs(impact.unchecked or {}) do
    local m = row(u.table, u.fileName)
    m.unchecked = true
    flag(m, "WARN", "columns not checked: " .. u.reason)
  end

  for _, a in ipairs(report.cost and report.cost.actions or {}) do
    -- With prodCompilerOptions the cost has the dev table's name, and the
    -- impact prod's, which is in dryRunAs.
    local m = by_name[a.name] or by_name[a.dryRunAs] or row(a.name, a.file, a.type)
    m.type = m.type or a.type
    if a.new and m.state ~= "deleted" then
      m.state = "new"
    end
    m.cost = {
      bytes = a.bytes,
      scan = a.bytes and bytes(a.bytes) or nil,
      usd = a.usd,
      accuracy = a.accuracy,
      delta_bytes = a.deltaBytes,
      delta = a.deltaBytes and change(a.deltaBytes) or nil,
      -- What an incremental table scans when it is built whole.
      rebuild_bytes = a.fullRefresh and a.fullRefresh.bytes or nil,
      rebuild = a.fullRefresh and bytes(a.fullRefresh.bytes) or nil,
      rebuild_usd = a.fullRefresh and a.fullRefresh.usd or nil,
      first_build = a.firstBuild,
      error = a.error,
    }
    if a.error then
      flag(m, "WARN", "cost not estimated: " .. a.error)
    end
    for _, w in ipairs(a.warnings or {}) do
      if w.kind == "partition_filter_not_checked" then
        flag(m, "WARN", "partition filter not checked on " .. w.table)
      else
        flag(m, "WARN", ("no partition filter on %s.%s"):format(w.table, w.column))
      end
    end
    -- What xf cost --attention lists: a run growing by 1 GiB or more.
    local growth = a.deltaBytes or a.bytes
    if growth and growth >= GIB then
      flag(m, "WARN", "scans " .. bytes(growth) .. " more per run")
    end
  end

  local order = { BLOCK = 1, WARN = 2, PASS = 3 }
  table.sort(out, function(a, b)
    if a.status ~= b.status then
      return order[a.status] < order[b.status]
    end
    return a.name < b.name
  end)
  return out
end

-- impact_verdict and cost_verdict sum up what xf impact or xf cost found, as
-- the verdict of xf check does for both.
local function impact_verdict(rows, impact)
  local kinds, readers, seen = { dropped = 0, retyped = 0, deleted = 0 }, 0, {}
  for _, m in ipairs(rows) do
    if m.state == "deleted" then
      kinds.deleted = kinds.deleted + 1
    end
    for _, c in ipairs(m.columns) do
      local kind = c.from and c.to and "retyped" or "dropped"
      kinds[kind] = kinds[kind] + 1
    end
    for _, d in ipairs(m.state ~= "new" and m.downstream or {}) do
      if not seen[d.name] then
        seen[d.name] = true
        readers = readers + 1
      end
    end
  end
  local parts = {}
  for _, k in ipairs{ { "dropped", "column" }, { "retyped", "column" }, { "deleted", "model" } } do
    if kinds[k[1]] > 0 then
      parts[#parts + 1] = plural(kinds[k[1]], k[2]) .. " " .. k[1]
    end
  end
  local text = #parts > 0 and (table.concat(parts, ", ") .. " · " .. plural(readers, "reader") .. " affected") or "no columns dropped or retyped"
  local unchecked = #(impact.unchecked or {})
  return text .. (unchecked > 0 and " · " .. plural(unchecked, "model") .. " not checked" or "")
end

local function cost_verdict(cost)
  if cost.pastRuns then
    return "xf has past runs here, not estimates: run xf cost in a terminal to see them"
  elseif #(cost.actions or {}) == 0 then
    return "nothing to dry run"
  end
  local bound = ({ lower = "≥ ", upper = "≤ " })[cost.totalBound] or ""
  local text = ("%s%s per run (≈ $%.4f)"):format(bound, bytes(cost.totalBytes), cost.totalUsd or 0)
  if cost.deltaTotalBytes then
    text = text .. " · " .. (cost.deltaTotalBytes == 0 and "no change" or change(cost.deltaTotalBytes)) .. " against the merge-base"
  end
  return text .. ((cost.unestimated or 0) > 0 and " · " .. cost.unestimated .. " not estimated" or "")
end

-- ---------------------------------------------------------------------------
-- Finding the project and running xf

local function is_file(path)
  local f = io.open(path, "r")
  if f then
    f:close()
  end
  return f ~= nil
end

-- project_root is the closest directory at or above dir that holds a Dataform
-- or dbt project, or nil.
local function project_root(dir)
  while dir and dir ~= "" do
    for _, name in ipairs(PROJECT_FILES) do
      if is_file(dir .. "/" .. name) then
        return dir
      end
    end
    dir = dir:match("^(.+)/[^/]+$")
  end
end

-- terminals lists the terminal blocks in a layout, the ones closest to block
-- id first.
local function terminals(layout, id, blocks)
  local function leaves(node, out)
    if node.split then
      leaves(node.split.before, out)
      leaves(node.split.after, out)
    elseif blocks[node.block_id] == TERMINAL then
      out[#out + 1] = node.block_id
    end
    return out
  end
  -- find returns the terminals around id, or nil when id isn't in node.
  local function find(node)
    if not node.split then
      return node.block_id == id and {} or nil
    end
    for _, sides in ipairs{ { "before", "after" }, { "after", "before" } } do
      local near = find(node.split[sides[1]])
      if near then
        return leaves(node.split[sides[2]], near)
      end
    end
  end
  return find(layout) or {}
end

-- neighbour_dir is the directory of the program in the terminal beside the
-- block: Rex doesn't tell a block where it was opened from.
local function neighbour_dir(id)
  local view = rex.session.view{}
  for _, window in ipairs(view and view.windows or {}) do
    for _, layer in ipairs(window.layers or {}) do
      local blocks = {}
      for _, b in ipairs(layer.blocks or {}) do
        blocks[b.block_id] = b.creator_name
      end
      if blocks[id] then
        for _, terminal in ipairs(terminals(layer.layout, id, blocks)) do
          local p = rex.block.call(TERMINAL, "process", { block_id = terminal })
          local cwd = p and p.foreground and p.foreground.cwd
          if cwd and project_root(cwd) then
            return cwd
          end
        end
      end
    end
  end
end

-- shell_path is the PATH of the user's interactive shell. Rex's own is the
-- system's when the Mac app started it, and rex.exec.login_path leaves out
-- what .zshrc adds, such as nvm's dataform.
local cached_path
local function shell_path()
  if not cached_path then
    local shell = os.getenv("SHELL") or "/bin/sh"
    local r = rex.exec({ shell, "-ilc", "printf '\\nXF_PATH=%s\\n' \"$PATH\"" }, { timeout = 10 })
    cached_path = r and r.stdout:match("\nXF_PATH=([^\n]+)") or rex.exec.login_path()
  end
  return cached_path
end

local function last_line(text)
  local last
  for line in text:gmatch("[^\r\n]+") do
    if line:match("%S") then
      last = line:match("^%s*(.-)%s*$")
    end
  end
  return last
end

-- selection is the rows the filter leaves, and the index of the selected one.
local function selection(self)
  local rows, index = {}, 1
  local want = (self.state.filter or ""):lower()
  for _, m in ipairs(self.cache.models or {}) do
    local text = (m.name .. " " .. (m.file or "") .. " " .. m.status):lower()
    if text:find(want, 1, true) then
      rows[#rows + 1] = m
      if m.name == self.state.selected then
        index = #rows
      end
    end
  end
  return rows, index
end

-- ---------------------------------------------------------------------------
-- Text to scroll, select and copy
--
-- rex.tui.text_view takes unstyled text, and a block that handles the mouse
-- gets the drags Rex would select text with. So the details do both here.

-- layout wraps paragraphs to width. A paragraph is a list of { text, style }
-- with the indent of its first line, and of the others in hang. A line is a
-- list of cells, one for each character. Its joint is what the wrap took out
-- before it, or nil when it starts a paragraph.
local function layout(paragraphs, width)
  local lines = {}
  for _, p in ipairs(paragraphs) do
    local indent = p.indent or 0
    local hang = p.hang or indent
    -- Leave room for text in a narrow pane.
    local most = math.max(0, width - 12)
    local line, used, space
    local function start(by, joint)
      by = math.min(by, most)
      line, used, space = { indent = by, joint = joint }, by, nil
      lines[#lines + 1] = line
    end
    local function put(cell)
      line[#line + 1] = cell
      used = used + cell.width
    end
    start(indent)
    for _, span in ipairs(p) do
      for ch in span[1]:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
        local cell = { text = ch, style = span[2], width = #ch == 1 and 1 or rex.text.width(ch) }
        if used + cell.width > width and #line > 0 then
          if ch == " " then
            start(hang, " ")
            cell = nil
          else
            -- Move the word to the next line, or split one that fills this.
            local word = {}
            if space then
              for i = space + 1, #line do
                word[#word + 1] = line[i]
              end
              for i = #line, space, -1 do
                line[i] = nil
              end
            end
            start(hang, space and " " or "")
            for _, c in ipairs(word) do
              put(c)
            end
          end
        end
        if cell then
          put(cell)
          if ch == " " and #line > 1 then
            space = #line
          end
        end
      end
    end
  end
  return lines
end

-- A pane is laid out text with a scroll position and maybe a selection: from
-- and to are places in the text, each { line, cell }.
local function new_pane(key, paragraphs)
  return { key = key, paragraphs = paragraphs, top = 1, height = 1, lines = {} }
end

local function scroll(pane, n)
  pane.top = math.max(1, math.min(pane.top + n, #pane.lines - pane.height + 1))
end

-- marked is the pane's selection in reading order, or nil.
local function marked(pane)
  local a, b = pane.from, pane.to
  if not a or not b then
    return
  end
  if b[1] < a[1] or b[1] == a[1] and b[2] < a[2] then
    a, b = b, a
  end
  return a, b
end

-- range is the cells of line n that the selection from a to b covers.
local function range(line, n, a, b)
  if not a or n < a[1] or n > b[1] then
    return 1, 0
  end
  return n == a[1] and math.max(1, a[2]) or 1, n == b[1] and math.min(#line, b[2]) or #line
end

-- marked_text is the selected text, with wrapped lines joined again.
local function marked_text(pane)
  local a, b = marked(pane)
  local out = {}
  for n = a and a[1] or 1, a and b[1] or 0 do
    local line = pane.lines[n]
    if n > a[1] then
      out[#out + 1] = line.joint or "\n"
    end
    if not line.joint and (n > a[1] or a[2] < 1) then
      out[#out + 1] = (" "):rep(line.indent)
    end
    local first, last = range(line, n, a, b)
    for i = first, last do
      out[#out + 1] = line[i].text
    end
  end
  return table.concat(out)
end

local function draw_pane(f, pane)
  local width = math.max(1, f.width - 2)
  if pane.width ~= width then
    -- Places in the text move when it wraps again.
    pane.lines, pane.width = layout(pane.paragraphs, width), width
    pane.from, pane.to = nil, nil
  end
  pane.height = f.height
  scroll(pane, 0)
  local a, b = marked(pane)
  for y = 1, math.min(f.height, #pane.lines - pane.top + 1) do
    local n = pane.top + y - 1
    local line = pane.lines[n]
    local first, last = range(line, n, a, b)
    local x, i = 2 + line.indent, 1
    while i <= #line do
      -- Print the cells that look the same at once.
      local on, st, text = i >= first and i <= last, line[i].style, {}
      while line[i] and line[i].style == st and (i >= first and i <= last) == on do
        text[#text + 1] = line[i].text
        i = i + 1
      end
      text = table.concat(text)
      if on then
        x = f:print(x, y, style.marked(text))
      else
        x = f:print(x, y, st and st(text) or text)
      end
    end
  end
end

-- place is the line and cell at column x of the pane's row y. Cell 0 is left
-- of the text, and one past the last is right of it.
local function place(pane, x, y)
  local n = math.max(1, math.min(#pane.lines, pane.top + y - 1))
  local line = pane.lines[n]
  local at = 2 + line.indent
  if x < at then
    return { n, 0 }
  end
  for i, cell in ipairs(line) do
    at = at + cell.width
    if x < at then
      return { n, i }
    end
  end
  return { n, #line + 1 }
end

-- word selects what is between the spaces around a place: a column, a table's
-- full name or a path, also when it wraps.
local function word(pane, at)
  local function step(n, i, by)
    local line = pane.lines[n]
    if line[i + by] then
      return n, i + by
    elseif by > 0 and pane.lines[n + 1] and pane.lines[n + 1].joint == "" then
      return n + 1, 1
    elseif by < 0 and line.joint == "" then
      return n - 1, #pane.lines[n - 1]
    end
  end
  local cell = pane.lines[at[1]][at[2]]
  if not cell or cell.text == " " then
    return
  end
  local ends = {}
  for _, by in ipairs{ -1, 1 } do
    local n, i = at[1], at[2]
    while true do
      local to_n, to_i = step(n, i, by)
      if not to_n or pane.lines[to_n][to_i].text:match("^[ ,]$") then
        break
      end
      n, i = to_n, to_i
    end
    ends[by] = { n, i }
  end
  pane.from, pane.to = ends[-1], ends[1]
end

-- ---------------------------------------------------------------------------
-- A model's details

local function details(self, m)
  local out = {}
  local function add(indent, ...)
    out[#out + 1] = { indent = indent, ... }
    return out[#out]
  end
  local function heading(title, note)
    add(0)
    add(0, { title, style.heading }, { note and "  " .. note or "", style.dim })
  end

  add(0, { " " .. m.status .. " ", badge[m.status] }, { "  " }, { short(m.name), style.bold }, { "  " .. m.state .. " " .. (m.type or ""), style.dim })
  add(0, { m.name, style.dim })
  if m.file then
    add(0, { m.file, style.dim })
  end

  if #m.reasons > 0 then
    heading("Why")
    for _, r in ipairs(m.reasons) do
      add(2, { "! ", style[m.status] }, { r }).hang = 4
    end
  end

  if shows(self, "impact") then
    local none = m.unchecked and "not checked" or m.state == "deleted" and "all gone, with the model" or "none dropped, retyped or added"
    heading("Columns", #m.columns + #m.added == 0 and none or nil)
    local width = 0
    for _, c in ipairs(m.columns) do
      width = math.max(width, math.min(32, rex.text.width(c.name)))
    end
    for _, c in ipairs(m.columns) do
      local gap = (" "):rep(math.max(0, width - rex.text.width(c.name)) + 2)
      if c.from and c.to then
        add(2, { "~ ", style.yellow }, { c.name }, { gap }, { c.from, style.dim }, { " → " }, { c.to, style.yellow }).hang = 4
      else
        add(2, { "- ", style.red }, { c.name }, { gap }, { c.kind, style.red }).hang = 4
      end
    end
    for _, c in ipairs(m.added) do
      add(2, { "+ ", style.green }, { c }).hang = 4
    end

    heading("Read downstream by", m.unchecked and "not checked" or #m.downstream == 0 and "nobody affected was found" or plural(#m.downstream, "reader"))
    if m.readers_error then
      add(2, { "! ", style.yellow }, { "This may be incomplete: " .. m.readers_error }).hang = 4
    end
    for i, d in ipairs(m.downstream) do
      if i > 1 then
        add(0)
      end
      add(2, { d.external and d.name or short(d.name), style.bold }, { d.changed_on_branch and "  changed on this branch" or "", style.dim })
      if #d.columns > 0 then
        add(4, { "reads ", style.dim }, { table.concat(d.columns, ", "), style.cyan }).hang = 10
      end
      if d.external then
        add(4, { "outside this project" .. (d.usage ~= "" and ", " .. d.usage or ""), style.dim })
      elseif parent(d.name) then
        add(4, { d.name, style.dim })
      end
      if d.file then
        add(4, { d.file, style.dim })
      end
    end
  end

  if shows(self, "cost") then
    heading(m.cost and m.cost.first_build and "Cost of the first, full build" or "Cost per run")
    local cost = m.cost or {}
    if cost.bytes then
      add(2, { cost.scan, style.bold }, { "  about $" .. ("%.4f"):format(cost.usd or 0) }, { "  " .. (cost.accuracy or "estimate"):lower(), style.dim })
      if m.state == "new" then
        add(2, { "new on this branch", style.dim })
      elseif cost.delta then
        local grew = cost.delta_bytes >= GIB and style.yellow or cost.delta_bytes < 0 and style.green or nil
        add(2, { cost.delta_bytes == 0 and "no change" or cost.delta, grew }, { " against the merge-base", style.dim })
      end
    else
      add(2, { cost.error or "no estimate", style.dim })
    end
    if cost.rebuild then
      add(2, { cost.rebuild, style.bold }, { ("  about $%.4f"):format(cost.rebuild_usd or 0) }, { "  for a full rebuild", style.dim })
    end
  end
  add(0)
  add(0, { "Project: " .. (self.state.dir or ""), style.dim })
  return out
end

-- show_details fills the details pane from the selected model. The pane stays,
-- with its scroll position, until the model or the check is another one.
local function show_details(self)
  local rows, i = selection(self)
  local m = rows[i] or false
  if not self.cache.pane or self.cache.pane.key ~= m then
    self.cache.pane = new_pane(m, m and details(self, m) or { { { "No model selected." } } })
  end
end

local function changed(self)
  if self.cache.details then
    show_details(self)
  end
  self:redraw()
end

local function title(self)
  local show = self.options.show or "all"
  return show == "all" and "xf" or "xf " .. show
end

local function finish(self, phase, err)
  self.cache.phase, self.cache.error, self.cache.progress = phase, err, nil
  if err then
    local paragraphs = {}
    for line in (err .. "\n"):gmatch("([^\r\n]*)\r?\n") do
      paragraphs[#paragraphs + 1] = { { line } }
    end
    self.cache.error_pane = new_pane(err, paragraphs)
  end
  self:set_title(title(self) .. " " .. (phase == "error" and "ERROR" or self.cache.gate))
  changed(self)
end

local function run_check(self, dir)
  local o = self.options
  local show = o.show or "all"
  if not COMMANDS[show] then
    return finish(self, "error", ('show must be "impact", "cost" or "all", not "%s".'):format(show))
  elseif o.fail_on and show == "cost" or o.fail_over and show == "impact" then
    return finish(self, "error", o.fail_on and show == "cost" and 'fail_on is about column impact, which show "cost" leaves out.'
      or 'fail_over is about query cost, which show "impact" leaves out.')
  end
  if not dir then
    return finish(self, "error", "No Dataform or dbt project in the pane beside this one.\n\nName one when opening the block:\n"
      .. "rex block new dev.xf.checks '{\"working_dir\":\"/path/to/project\"}'")
  end
  if dir:sub(1, 1) == "~" then
    dir = (os.getenv("HOME") or "") .. dir:sub(2)
  end
  dir = project_root(dir) or dir
  self.state.dir = dir

  local fail_on = o.fail_on or "critical"
  local argv = { o.xf or "xf", COMMANDS[show], "--json", "--dir", dir }
  if fail_on ~= "none" and show ~= "cost" then
    argv[#argv + 1] = "--fail-on=" .. fail_on
  end
  if o.fail_over then
    argv[#argv + 1] = "--fail-over=" .. o.fail_over
  end

  local tail = ""
  local h, err = rex.exec.start(argv, {
    env = { PATH = shell_path(), NO_COLOR = "1" },
    stderr = function(chunk)
      tail = (tail .. chunk):sub(-4096)
      self.cache.log = ((self.cache.log or "") .. chunk):sub(-65536)
      self.cache.progress = last_line(tail)
      self:redraw()
    end,
  })
  if not h then
    return finish(self, "error", "Could not run xf: " .. tostring(err))
  end
  self.cache.process = h
  local r = h:wait()
  self.cache.process = nil
  if self.cache.closed then
    return
  end

  -- xf exits 0, 1 when a gate trips, or 2 when it could check nothing.
  local report = r and r.stdout ~= "" and rex.json.decode(r.stdout)
  if not report or r.code < 0 or r.code > 1 then
    local log = self.cache.log or ""
    return finish(self, "error", log ~= "" and log or ("xf " .. COMMANDS[show] .. " failed with status " .. tostring(r and r.code)))
  end
  if show ~= "all" then
    -- xf check has the same two reports inside its own.
    report = { [show] = report }
  end
  local ok, rows = pcall(models, report, fail_on)
  if not ok then
    return finish(self, "error", "Could not read xf's report: " .. tostring(rows))
  end
  self.cache.models = rows
  local look = report.worthAComment
  if show ~= "all" then
    look = rows[1] and rows[1].status ~= "PASS"
  end
  self.cache.gate = r.code == 1 and "BLOCK" or look and "WARN" or "PASS"
  self.cache.verdict = show == "impact" and impact_verdict(rows, report.impact) or show == "cost" and cost_verdict(report.cost) or report.verdict
  self.cache.past_runs = show == "cost" and report.cost.pastRuns ~= nil
  self.cache.impact_error, self.cache.cost_error = report.impactError, report.costError
  self.cache.checked_at = os.date("!%Y-%m-%dT%H:%M:%SZ")
  self.cache.checked_clock = os.date("%H:%M")
  finish(self, "ready")
end

-- start runs a check once the project is known. A block that just opened may
-- not be in its window yet, so it looks beside itself for up to 3 seconds.
-- The check is the plugin's work, not the block's: a block handles no key
-- while its own callback waits. That work has no session to look in, and is
-- done one piece at a time, so two xf blocks check one after the other.
local function start(self, tries)
  local dir = self.options.working_dir or self.state.dir or neighbour_dir(self.id)
  if not dir and tries > 0 then
    self:after(0.25, function(block)
      start(block, tries - 1)
    end)
    return
  end
  rex.after(0, function()
    if not self.cache.closed then
      run_check(self, dir)
    end
  end)
end

-- refresh starts a check and says whether it did.
local function refresh(self)
  if self.cache.phase == "checking" then
    return false
  end
  self.cache.phase, self.cache.error, self.cache.log = "checking", nil, nil
  self.cache.progress = "Starting xf " .. (COMMANDS[self.options.show or "all"] or "")
  self:set_title(title(self) .. " checking")
  self:redraw()
  start(self, 12)
  return true
end

-- ---------------------------------------------------------------------------
-- Answers to rex block call

-- public is a model without what the block didn't check: no readers and
-- readers not looked for aren't the same answer.
local function public(self, m)
  local dir = self.state.dir
  local impact = shows(self, "impact") and not m.unchecked
  return {
    name = m.name,
    file = m.file,
    path = m.file and dir and (dir .. "/" .. m.file) or nil,
    type = m.type,
    state = m.state,
    status = m.status,
    reasons = rex.json.array(m.reasons),
    column_changes = impact and rex.json.array(m.changes) or nil,
    added_columns = impact and rex.json.array(m.added) or nil,
    downstream = impact and rex.json.array(m.downstream) or nil,
    downstream_error = m.readers_error,
    cost = m.cost,
  }
end

local function summary(self)
  local c = self.cache
  return {
    show = self.options.show or "all",
    phase = c.phase,
    gate = c.gate,
    verdict = c.verdict,
    checked_at = c.checked_at,
    project_dir = self.state.dir,
    progress = c.progress,
    error = c.error,
    impact_error = c.impact_error,
    cost_error = c.cost_error,
  }
end

-- ---------------------------------------------------------------------------
-- The screen

-- HEADER is the rows above the list or the text.
local HEADER = 3

-- open_pane is the text on screen, or nil when the list is.
local function open_pane(self)
  if self.cache.phase == "error" then
    return self.cache.error_pane
  end
  return self.cache.details and self.cache.pane or nil
end

-- move goes n rows down the list, or n lines down the text.
local function move(self, n)
  local pane = open_pane(self)
  if pane then
    scroll(pane, n)
    return self:redraw()
  end
  local rows, i = selection(self)
  if #rows > 0 then
    self.state.selected = rows[math.max(1, math.min(#rows, i + n))].name
    changed(self)
  end
end

local function page(self)
  local on = open_pane(self) or self.cache.list
  return math.max(1, (on and on.height or 10) - 1)
end

-- STEPS is how far each navigation key moves in the list or the text.
local STEPS = {
  up = function() return -1 end,
  down = function() return 1 end,
  pageup = function(self) return -page(self) end,
  pagedown = page,
  home = function() return -math.huge end,
  ["end"] = function() return math.huge end,
}
STEPS.k, STEPS.j = STEPS.up, STEPS.down

local function toggle_details(self)
  if self.cache.phase ~= "error" then
    self.cache.details = not self.cache.details
    changed(self)
  end
end

-- copy_marked copies the selection, and says so at the bottom for a while.
local function copy_marked(self, pane)
  local text = marked_text(pane)
  if not text:match("%S") then
    return
  end
  self:copy(text)
  local notice = { "Copied " .. (text:find("\n") and plural(select(2, text:gsub("\n", "")) + 1, "line") or rex.text.truncate(text, 60)) }
  self.cache.notice = notice
  self:after(2, function(block)
    if block.cache.notice == notice then
      block.cache.notice = nil
      block:redraw()
    end
  end)
end

-- twice says whether a press is the second of a double click.
local function twice(self, ev)
  local at = ev.x .. "," .. ev.y
  if self.cache.pressed == at then
    self.cache.pressed = nil
    return true
  end
  self.cache.pressed = at
  self:after(0.4, function(block)
    if block.cache.pressed == at then
      block.cache.pressed = nil
    end
  end)
  return false
end

-- mouse_text selects text: a drag what it covers, a double click a word.
local function mouse_text(self, pane, ev)
  local y = ev.y - HEADER
  if ev.kind == "press" then
    pane.from, pane.to = nil, nil
    if y >= 1 and y <= pane.height and pane.top + y - 1 <= #pane.lines then
      local at = place(pane, ev.x, y)
      if twice(self, ev) then
        word(pane, at)
        copy_marked(self, pane)
      else
        pane.anchor = at
      end
    end
  elseif ev.kind == "move" and pane.anchor then
    -- A drag past the text scrolls it.
    if y < 1 then
      scroll(pane, -1)
    elseif y > pane.height then
      scroll(pane, 1)
    end
    local at = place(pane, ev.x, math.max(1, math.min(y, pane.height)))
    -- A shaky click isn't a drag.
    if pane.from or at[1] ~= pane.anchor[1] or at[2] ~= pane.anchor[2] then
      pane.from, pane.to = pane.anchor, at
    end
  elseif ev.kind == "release" and pane.anchor then
    pane.anchor = nil
    copy_marked(self, pane)
  end
  self:redraw()
end

local function mouse_list(self, ev)
  local rows = selection(self)
  local i = ev.kind == "press" and self.cache.list and self.cache.list:at(ev.x, ev.y)
  if i and rows[i] then
    self.state.selected = rows[i].name
    if twice(self, ev) then
      toggle_details(self)
    else
      changed(self)
    end
  end
end

-- count is how many columns a model retypes, or drops.
local function count(m, retyped)
  if m.unchecked then
    return "?"
  end
  local n = 0
  for _, c in ipairs(m.columns) do
    if (c.from ~= nil and c.to ~= nil) == retyped then
      n = n + 1
    end
  end
  return n > 0 and tostring(n) or "-"
end

-- COLUMNS are the columns of the list, each with the part it belongs to, and
-- the width of the pane it needs.
local COLUMNS = {
  { title = "GATE", cell = function(m) return style[m.status](m.status) end },
  { title = "MODEL", cell = function(m) return short(m.name) .. (m.state ~= "changed" and (" (" .. m.state .. ")") or "") end },
  { title = "DROPPED", width = 8, only = "impact", from = 56, cell = function(m) return m.state == "deleted" and "all" or count(m, false) end },
  { title = "RETYPED", width = 8, only = "impact", from = 56, cell = function(m) return count(m, true) end },
  { title = "DOWNSTREAM", width = 11, part = "impact", cell = function(m) return m.unchecked and "?" or #m.downstream > 0 and tostring(#m.downstream) or "-" end },
  { title = "SCAN", width = 11, part = "cost", cell = function(_, cost) return cost.scan or "-" end },
  { title = "CHANGE", width = 12, part = "cost", from = 70, cell = function(m, cost) return m.state == "new" and "new" or cost.delta or "-" end },
  { title = "REBUILD", width = 11, only = "cost", from = 56, cell = function(_, cost) return cost.rebuild or "-" end },
}

-- list_columns is the ones to draw in a pane this wide, and in others the
-- width of all but the model's.
local function list_columns(self, width)
  local out = { others = 6 }
  for _, c in ipairs(COLUMNS) do
    local room = width >= (c.from or 0)
    if room and (not c.part or shows(self, c.part)) and (not c.only or c.only == self.options.show) then
      out[#out + 1] = c
      out.others = out.others + (c.width or 0)
    end
  end
  -- Rex leaves a space between columns.
  out.others = out.others + #out - 1
  return out
end

local function draw_list(self, f)
  local rows, i = selection(self)
  if #rows == 0 then
    local text = "No changed models on this branch."
    if self.cache.phase == "idle" then
      text = "Press r to check this branch."
    elseif self.cache.phase == "checking" and not self.cache.models then
      text = "Checking..."
    elseif self.cache.past_runs then
      text = "No estimates to list."
    elseif (self.state.filter or "") ~= "" then
      text = "No changed model matches the filter."
    end
    f:print(2, 1, style.dim(text))
    self.cache.list = nil
    return
  end
  local list = list_columns(self, f.width)
  local columns, titles = {}, {}
  for n, c in ipairs(list) do
    columns[n] = c.width and { width = c.width, align = "right" } or c.title == "GATE" and 6 or math.max(8, f.width - list.others)
    titles[n] = c.title
  end
  local header, body = f:cut_top(1)
  header:list{ items = { titles }, columns = columns, row = function(t)
    local cells = {}
    for n, title in ipairs(t) do
      cells[n] = style.dim(title)
    end
    return cells
  end }
  self.cache.list = body:list{
    items = rows,
    selected = i,
    last = self.cache.list,
    columns = columns,
    row = function(m)
      local cells = {}
      for n, c in ipairs(list) do
        cells[n] = c.cell(m, m.cost or {})
      end
      return cells
    end,
  }
end

rex.block_type{
  name = "dev.xf.checks",
  title = "xf checks",
  description = "The Dataform or dbt models a branch changes, with their downstream impact, query cost and xf check's gate.",
  options = {
    working_dir = "string?",
    show = "string?",
    fail_on = "string?",
    fail_over = "string?",
    xf = "string?",
  },

  create = function(self)
    self.cache.phase = "idle"
    self:set_title(title(self))
    -- state is empty in a new block, and saved in one Rex brings back. That
    -- one waits for r: a check on Databricks can start a billed warehouse.
    if not self.state.opened then
      self.state.opened = true
      refresh(self)
    end
  end,

  close = function(self)
    self.cache.closed = true
    if self.cache.process then
      self.cache.process:kill()
    end
  end,

  draw = function(self, f)
    local c = self.cache
    local top, rest = f:cut_top(HEADER)
    local body, foot = rest:cut_bottom(1)

    local project = self.state.dir and self.state.dir:match("[^/]+$") or "xf"
    local gate = c.phase == "error" and "ERROR" or c.gate
    local x = top:print(2, 1, style.bold(project))
    if (self.options.show or "all") ~= "all" then
      x = top:print(x + 2, 1, self.options.show)
    end
    if gate then
      x = top:print(x + 2, 1, style[gate](gate))
    end
    if c.checked_clock then
      x = top:print(x + 2, 1, style.dim("checked " .. c.checked_clock))
    end
    if (self.state.filter or "") ~= "" then
      x = top:print(x + 2, 1, style.dim("filter: " .. self.state.filter))
    end
    local line = c.phase == "checking" and c.progress or c.phase ~= "error" and c.verdict or ""
    top:print(2, 2, style.dim(rex.text.truncate(line, math.max(0, top.width - 2))))

    top:print(1, 3, style.dim(("─"):rep(top.width)))

    local pane = open_pane(self)
    if pane then
      draw_pane(body, pane)
      if #pane.lines > pane.height then
        local text = ("%d-%d of %d"):format(pane.top, pane.top + pane.height - 1, #pane.lines)
        if x + #text + 2 < top.width then
          top:print(top.width - #text, 1, style.dim(text))
        end
      end
    else
      draw_list(self, body)
    end
    if c.notice then
      foot:print(2, 1, style.green(rex.text.truncate(c.notice[1], math.max(0, foot.width - 2))))
    elseif pane then
      foot:hints{
        { key = "↑↓", label = "scroll" },
        { key = "drag", label = "copy" },
        { key = c.phase == "error" and "r" or "esc", label = c.phase == "error" and "try again" or "list" },
      }
    else
      foot:hints{
        { key = "enter", label = "details" },
        { key = "/", label = "filter" },
        { key = "r", label = "refresh" },
      }
    end
  end,

  -- Keys not under keys come here, the only callback that gets the event.
  key = function(self, ev)
    if STEPS[ev.key] then
      move(self, STEPS[ev.key](self))
    end
  end,

  keys = {
    enter = toggle_details,
    escape = function(self)
      if self.cache.details then
        self.cache.details = false
      else
        self.state.filter = nil
      end
      changed(self)
    end,
    r = function(self)
      refresh(self)
    end,
    ["/"] = function(self)
      local text = self:input{ title = "Filter models", text = self.state.filter or "" }
      if text then
        self.state.filter = text
        self.cache.details = false
        changed(self)
      end
    end,
  },

  on = {
    mouse = function(self, ev)
      local pane = open_pane(self)
      if ev.kind == "wheel" then
        move(self, ev.dy or 0)
      elseif pane then
        mouse_text(self, pane, ev)
      else
        mouse_list(self, ev)
      end
    end,
  },

  methods = {
    selected = {
      description = "Return the highlighted model with its file, gate status, downstream readers and query cost, and the state of the check it came from. model is left out when nothing is highlighted.",
      run = function(self)
        local rows, i = selection(self)
        local out = summary(self)
        out.model = rows[i] and public(self, rows[i]) or nil
        return out
      end,
    },
    models = {
      description = "Return every changed model as selected does, whatever the filter shows.",
      run = function(self)
        local out = summary(self)
        out.models = {}
        for i, m in ipairs(self.cache.models or {}) do
          out.models[i] = public(self, m)
        end
        out.models = rex.json.array(out.models)
        return out
      end,
    },
    refresh = {
      description = "Start xf check again and return at once. Call selected until phase is ready or error.",
      run = function(self)
        return { started = refresh(self), phase = self.cache.phase }
      end,
    },
  },
}
