// Commands that work with the selection.
twinfm.plugin({ name: "File tools", version: "1.0", description: "Count lines and words, copy names, git status" });

twinfm.command({
  id: "count", title: "Count lines and words", keys: "Ctrl+Alt+W",
  run: function (ctx) {
    if (!ctx.panel.local) { twinfm.message("Works with local files only."); return; }
    var lines = 0, words = 0, files = 0, report = "";
    ctx.panel.selected.forEach(function (p) {
      var st = twinfm.fs.stat(p);
      if (st.isDir || st.size > 20 * 1024 * 1024) return;
      var text = twinfm.fs.readText(p);
      var l = text.split("\n").length, w = (text.match(/\S+/g) || []).length;
      lines += l; words += w; files++;
      report += "| " + twinfm.path.base(p) + " | " + l + " | " + w + " |\n";
    });
    twinfm.showMarkdown("Line count", "| File | Lines | Words |\n|---|---|---|\n" + report +
      "| **Total (" + files + " files)** | **" + lines + "** | **" + words + "** |");
  }
});

twinfm.command({
  id: "copy-names", title: "Copy file names",
  run: function (ctx) {
    var names = ctx.panel.selected.map(function (p) { return twinfm.path.base(p); });
    twinfm.setClipboard(names.join("\n"));
    twinfm.status("Copied " + names.length + " name(s)");
  }
});

twinfm.command({
  id: "git-status", title: "Git status here",
  run: function (ctx) {
    if (!ctx.panel.local) { twinfm.message("Not a local folder."); return; }
    var r = twinfm.exec("git", ["status", "--short", "--branch"], { dir: ctx.panel.dir });
    twinfm.showText("git status — " + ctx.panel.dir, r.code === 0 ? (r.stdout || "clean") : r.stderr);
  }
});

twinfm.command({
  id: "new-file", title: "New file…", keys: "",
  run: function (ctx) {
    if (!ctx.panel.local) { twinfm.message("Not a local folder."); return; }
    var name = twinfm.prompt("File name", "new.txt");
    if (!name) return;
    var p = twinfm.path.join(ctx.panel.dir, name);
    if (twinfm.fs.exists(p) && !twinfm.confirm(name + " exists. Overwrite?")) return;
    twinfm.fs.writeText(p, "");
    twinfm.refresh();
    twinfm.select([name]);
  }
});
