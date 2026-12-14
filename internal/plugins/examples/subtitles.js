// Subtitles preview: .srt and .vtt as a list of lines with their times, the
// total length, and the lines too fast to read or overlapping the next.
twinfm.plugin({ name: "Subtitles", version: "1.0", description: "Shows .srt and .vtt subtitles with times and reading speed" });

var timeRe = /(\d{1,2}:)?(\d{1,2}):(\d{2})[,.](\d{3})\s*-->\s*(\d{1,2}:)?(\d{1,2}):(\d{2})[,.](\d{3})/;

function ms(h, m, s, f) { return ((parseInt(h || "0", 10) * 60 + parseInt(m, 10)) * 60 + parseInt(s, 10)) * 1000 + parseInt(f, 10); }
function clock(t) {
  var s = Math.floor(t / 1000), p = function (n) { return (n < 10 ? "0" : "") + n; };
  return p(Math.floor(s / 3600)) + ":" + p(Math.floor(s / 60) % 60) + ":" + p(s % 60);
}

function subtitles(text) {
  var cues = [], cur = null;
  text.replace(/^﻿/, "").split(/\r?\n/).forEach(function (l) {
    var m = l.match(timeRe);
    if (m) {
      cur = { from: ms(m[1] && m[1].slice(0, -1), m[2], m[3], m[4]), to: ms(m[5] && m[5].slice(0, -1), m[6], m[7], m[8]), text: [] };
      cues.push(cur);
    } else if (l.trim() === "") {
      cur = null;
    } else if (cur) {
      cur.text.push(l.replace(/<[^>]*>/g, "").trim()); // <i>, <c.yellow>…
    }
  });
  if (cues.length === 0) return null;
  var fast = 0, overlaps = 0, out = [];
  cues.forEach(function (c, i) {
    var line = c.text.join(" "), secs = Math.max(0.001, (c.to - c.from) / 1000), cps = line.length / secs;
    var notes = [];
    if (cps > 21) { notes.push(Math.round(cps) + " chars/s"); fast++; }
    if (i + 1 < cues.length && cues[i + 1].from < c.to) { notes.push("overlaps the next"); overlaps++; }
    out.push(clock(c.from) + "  " + line + (notes.length ? "   [" + notes.join(", ") + "]" : ""));
  });
  var head = cues.length + " lines, " + clock(cues[cues.length - 1].to) + " long";
  if (fast) head += "; too fast to read (over 21 characters a second): " + fast;
  if (overlaps) head += "; overlapping: " + overlaps;
  return head + "\n\n" + out.join("\n");
}

twinfm.previewer({
  extensions: ["srt", "vtt"],
  preview: function (file) {
    if (file.size > 16 * 1024 * 1024) return null;
    var s = subtitles(twinfm.fs.readText(file.path));
    return s === null ? null : { text: s };
  }
});
