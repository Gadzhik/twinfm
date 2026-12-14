// .log summary: how many lines of each level, the most frequent errors and
// the last errors and warnings, with their line numbers. T in F3 shows the
// whole log.
twinfm.plugin({ name: "Log summary", version: "1.0", description: "Sums up .log files: levels, frequent errors, the last ones" });

var levelRe = /\b(FATAL|CRITICAL|CRIT|ERROR|ERR|EXCEPTION|PANIC|WARNING|WARN|INFO|NOTICE|DEBUG|TRACE)\b/i;
var dateRe = /\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2})?/;
var levelOf = { FATAL: "ERROR", CRITICAL: "ERROR", CRIT: "ERROR", ERR: "ERROR", EXCEPTION: "ERROR", PANIC: "ERROR", WARNING: "WARN", NOTICE: "INFO" };

// the shape of a message: numbers, hex ids and quoted values left out, so
// "timeout after 31 ms" and "timeout after 52 ms" count as one
function shape(line) {
  return line.replace(dateRe, "").replace(/"[^"]*"|'[^']*'/g, "\"…\"").replace(/\b0x[0-9a-f]+\b|\b[0-9a-f]{8,}\b|\d+/gi, "#").trim();
}

function logSummary(text) {
  var lines = text.replace(/\r?\n$/, "").split(/\r?\n/), counts = { ERROR: 0, WARN: 0, INFO: 0, DEBUG: 0, TRACE: 0 };
  var shapes = {}, last = [], first = "", end = "";
  for (var i = 0; i < lines.length; i++) {
    var l = lines[i];
    var d = l.match(dateRe);
    if (d) { if (!first) first = d[0]; end = d[0]; }
    var m = l.match(levelRe);
    if (!m) continue;
    var lv = m[1].toUpperCase();
    lv = levelOf[lv] || lv;
    counts[lv] = (counts[lv] || 0) + 1;
    if (lv === "ERROR" || lv === "WARN") {
      var s = shape(l);
      shapes[s] = shapes[s] || { n: 0, line: i + 1, text: l };
      shapes[s].n++;
      last.push((i + 1) + ": " + l);
      if (last.length > 100) last.shift();
    }
  }
  var out = [lines.length + " lines"];
  if (first) out[0] += ", " + first + " … " + end;
  out.push(Object.keys(counts).filter(function (k) { return counts[k] > 0; }).map(function (k) { return k + " " + counts[k]; }).join(", ") || "no levels found");
  var top = Object.keys(shapes).map(function (k) { return shapes[k]; }).sort(function (a, b) { return b.n - a.n; }).slice(0, 10);
  if (top.length) {
    out.push("", "The most frequent errors and warnings (times, first line):");
    top.forEach(function (t) { out.push(("     " + t.n).slice(-6) + "  " + t.line + ": " + t.text.trim().slice(0, 300)); });
    out.push("", "The last " + last.length + " errors and warnings:");
    out = out.concat(last.map(function (l) { return l.slice(0, 500); }));
  }
  out.push("", "(T shows the whole log)");
  return out.join("\n");
}

twinfm.previewer({
  extensions: ["log"],
  preview: function (file) {
    if (file.size > 64 * 1024 * 1024) return null; // too big to read whole: the text view pages it
    return { text: logSummary(twinfm.fs.readText(file.path)) };
  }
});
