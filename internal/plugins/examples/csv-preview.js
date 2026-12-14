// CSV / TSV preview: shows tables as a formatted table in quick view (Ctrl+Q) and F3.
twinfm.plugin({ name: "CSV preview", version: "1.0", description: "Shows .csv and .tsv files as tables" });

function parseLine(line, sep) {
  var out = [], cur = "", q = false;
  for (var i = 0; i < line.length; i++) {
    var c = line[i];
    if (q) {
      if (c === '"' && line[i + 1] === '"') { cur += '"'; i++; }
      else if (c === '"') q = false;
      else cur += c;
    } else if (c === '"') q = true;
    else if (c === sep) { out.push(cur); cur = ""; }
    else cur += c;
  }
  out.push(cur);
  return out;
}

twinfm.previewer({
  extensions: ["csv", "tsv"],
  preview: function (file) {
    var sep = file.ext.toLowerCase() === "tsv" ? "\t" : ",";
    var lines = twinfm.fs.readText(file.path).split(/\r?\n/).filter(function (l) { return l.length > 0; });
    if (lines.length === 0) return { text: "(empty)" };
    if (sep === "," && lines[0].indexOf(";") >= 0 && lines[0].indexOf(",") < 0) sep = ";";
    var rows = lines.slice(0, 500).map(function (l) { return parseLine(l, sep); });
    // a cell is text: "![x](https://…)" in it would be a picture fetched
    // from that site when shown, telling it who looks; a zero-width space
    // breaks a link, a picture or HTML without showing
    var esc = function (s) { return s.replace(/\|/g, "\\|").replace(/\]\(/g, "]\u200b(").replace(/</g, "<\u200b"); };
    var md = "| " + rows[0].map(esc).join(" | ") + " |\n| " + rows[0].map(function () { return "---"; }).join(" | ") + " |\n";
    for (var r = 1; r < rows.length; r++) md += "| " + rows[r].map(esc).join(" | ") + " |\n";
    md += "\n" + (lines.length - 1) + " rows, " + rows[0].length + " columns" + (lines.length > 500 ? " (first 500 shown)" : "");
    return { markdown: md };
  }
});
