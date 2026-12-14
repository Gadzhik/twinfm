// Commands for a code folder: the TODOs in it, opening it in VS Code, and
// line endings.
twinfm.plugin({ name: "Developer tools", version: "1.0", description: "TODO/FIXME list, open in VS Code, line endings" });

var skipDirs = { ".git": 1, "node_modules": 1, "vendor": 1, ".venv": 1, "venv": 1, "__pycache__": 1, "dist": 1, "build": 1, "target": 1, ".idea": 1, ".vs": 1 };
var codeExt = /\.(go|js|jsx|ts|tsx|mjs|py|rb|rs|java|kt|kts|c|cc|cpp|h|hpp|cs|swift|php|sh|ps1|lua|sql|html|css|scss|vue|svelte|md|txt|yaml|yml|toml|ini|cfg|conf|json|xml|gradle|cmake|mk|dart|scala|ex|exs|erl|hs|zig|nim|r|jl|pl|tf)$/i;
var todoRe = /\b(TODO|FIXME|HACK|XXX|BUG)\b[:(]?(.*)$/;

// files gives the text files under the selection (a folder is walked)
function files(paths, limit) {
  var out = [];
  var walk = function (p) {
    if (out.length >= limit) return;
    var st = twinfm.fs.stat(p);
    if (st.isDir) {
      if (skipDirs[st.name]) return;
      twinfm.fs.list(p).forEach(function (e) { walk(e.path); });
    } else if (codeExt.test(st.name) && st.size < 2 * 1024 * 1024) {
      out.push(p);
    }
  };
  paths.forEach(walk);
  return out;
}

twinfm.command({
  id: "todo", title: "TODO and FIXME here", keys: "",
  run: function (ctx) {
    if (!ctx.panel.local) { twinfm.message("Works with local folders only."); return; }
    var sel = ctx.panel.cursor ? ctx.panel.selected : [ctx.panel.dir];
    var list = files(sel, 20000), found = [], counts = {};
    list.forEach(function (p) {
      var lines = twinfm.fs.readText(p).split(/\r?\n/);
      for (var i = 0; i < lines.length; i++) {
        var m = lines[i].match(todoRe);
        if (!m) continue;
        counts[m[1]] = (counts[m[1]] || 0) + 1;
        var rel = p.indexOf(ctx.panel.dir) === 0 ? p.slice(ctx.panel.dir.length).replace(/^[\\\/]/, "") : p;
        found.push(rel + ":" + (i + 1) + ": " + m[1] + " " + m[2].replace(/^[\s:]+/, "").replace(/\s*(\*\/|-->)\s*$/, "").slice(0, 200));
      }
    });
    var head = found.length + " in " + list.length + " files" + (list.length >= 20000 ? " (the first 20000)" : "") +
      (found.length ? ": " + Object.keys(counts).map(function (k) { return k + " " + counts[k]; }).join(", ") : "");
    twinfm.showText("TODO — " + ctx.panel.dir, head + "\n\n" + found.join("\n"));
  }
});

twinfm.command({
  id: "vscode", title: "Open in VS Code", keys: "",
  run: function (ctx) {
    if (!ctx.panel.local) { twinfm.message("Works with local folders only."); return; }
    var target = ctx.panel.cursor || ctx.panel.dir;
    try {
      var r = twinfm.exec("code", [target], { dir: ctx.panel.dir });
      if (r.code !== 0) twinfm.message(r.stderr || ("code exited with " + r.code));
      else twinfm.status("Opened in VS Code: " + twinfm.path.base(target));
    } catch (e) {
      twinfm.message("VS Code's \"code\" command was not found. In VS Code: Ctrl+Shift+P → \"Shell Command: Install 'code' command in PATH\" (on Windows the installer adds it).");
    }
  }
});

// lineEndings converts text; it keeps a file that is not UTF-8 as it is
// (read as text it would come back with its letters replaced)
function lineEndings(text, crlf) {
  var lf = text.replace(/\r\n/g, "\n");
  return crlf ? lf.replace(/\n/g, "\r\n") : lf;
}

twinfm.command({
  id: "line-endings", title: "Line endings: LF or CRLF…", keys: "",
  run: function (ctx) {
    if (!ctx.panel.local) { twinfm.message("Works with local files only."); return; }
    var to = twinfm.prompt("Line endings for the selected files: LF (Linux, macOS) or CRLF (Windows)", "LF");
    if (to === null) return;
    to = to.trim().toUpperCase();
    if (to !== "LF" && to !== "CRLF") { twinfm.message("LF or CRLF."); return; }
    var changed = 0, skipped = [];
    ctx.panel.selected.forEach(function (p) {
      var st = twinfm.fs.stat(p);
      if (st.isDir) { skipped.push(st.name + " (a folder)"); return; }
      if (st.size > 20 * 1024 * 1024) { skipped.push(st.name + " (over 20 MB)"); return; }
      var t = twinfm.fs.readText(p);
      if (t.indexOf("\0") >= 0) { skipped.push(st.name + " (not text)"); return; }
      if (t.indexOf("�") >= 0) { skipped.push(st.name + " (not UTF-8)"); return; }
      var u = lineEndings(t, to === "CRLF");
      if (u !== t) { twinfm.fs.writeText(p, u); changed++; }
    });
    twinfm.refresh();
    var msg = "Changed to " + to + ": " + changed + " file(s)";
    if (skipped.length) twinfm.message(msg + "\nLeft as they are: " + skipped.join(", "));
    else twinfm.status(msg);
  }
});
