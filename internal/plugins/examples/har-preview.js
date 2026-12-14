// HAR preview: a browser's saved network log (DevTools → Network → Save all
// as HAR) as a table of requests, with the slowest and largest, and a
// warning when it holds cookies or passwords, as most do.
twinfm.plugin({ name: "HAR preview", version: "1.0", description: "Shows .har network logs: requests, slowest, largest, secrets inside" });

function size(n) {
  if (n < 0 || n === undefined) return "?";
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB";
  return (n / 1024 / 1024).toFixed(1) + " MB";
}
function pad(s, n) { s = String(s); return s.length >= n ? s : s + new Array(n - s.length + 1).join(" "); }
function left(s, n) { s = String(s); return s.length >= n ? s : new Array(n - s.length + 1).join(" ") + s; }

function harPreview(text) {
  var har;
  try { har = JSON.parse(text); } catch (e) { return null; }
  var es = har && har.log && har.log.entries;
  if (!es) return null;
  var total = 0, time = 0, status = {}, hosts = {}, secrets = {};
  var rows = es.map(function (e) {
    var rq = e.request || {}, rs = e.response || {};
    var n = (rs.content && rs.content.size > 0) ? rs.content.size : (rs.bodySize > 0 ? rs.bodySize : 0);
    total += n; time += e.time || 0;
    var cls = rs.status ? Math.floor(rs.status / 100) + "xx" : "failed";
    status[cls] = (status[cls] || 0) + 1;
    var host = (String(rq.url).match(/^[a-z]+:\/\/([^\/?#]+)/i) || [, "?"])[1];
    hosts[host] = (hosts[host] || 0) + 1;
    (rq.headers || []).concat(rs.headers || []).forEach(function (h) {
      var k = String(h.name).toLowerCase();
      if (k === "cookie" || k === "set-cookie" || k === "authorization" || k === "proxy-authorization" || k.indexOf("token") >= 0 || k.indexOf("api-key") >= 0) secrets[k] = (secrets[k] || 0) + 1;
    });
    if (rq.postData && /pass(word)?=|"pass(word)?"\s*:/i.test(rq.postData.text || "")) secrets["a password in a form"] = (secrets["a password in a form"] || 0) + 1;
    return { method: rq.method || "?", status: rs.status || "—", size: n, time: Math.round(e.time || 0), url: String(rq.url) };
  });
  var line = function (r) { return pad(r.method, 7) + left(r.status, 4) + left(size(r.size), 10) + left(r.time + " ms", 10) + "  " + r.url.slice(0, 200); };
  var out = [es.length + " requests, " + size(total) + ", " + Math.round(time / 1000) + " s in all",
    Object.keys(status).sort().map(function (k) { return k + " " + status[k]; }).join(", ")];
  var sk = Object.keys(secrets);
  if (sk.length) out.push("", "WARNING: holds " + sk.map(function (k) { return k + " (" + secrets[k] + ")"; }).join(", ") +
    ".", "Whoever gets this file can use the sessions in it: share it only with these taken out."); // the view does not wrap
  out.push("", "Hosts: " + Object.keys(hosts).sort(function (a, b) { return hosts[b] - hosts[a]; }).slice(0, 10).map(function (h) { return h + " " + hosts[h]; }).join(", "));
  out.push("", "The slowest:");
  rows.slice().sort(function (a, b) { return b.time - a.time; }).slice(0, 5).forEach(function (r) { out.push(line(r)); });
  out.push("", "The largest:");
  rows.slice().sort(function (a, b) { return b.size - a.size; }).slice(0, 5).forEach(function (r) { out.push(line(r)); });
  out.push("", "All, in order:");
  rows.slice(0, 2000).forEach(function (r) { out.push(line(r)); });
  return out.join("\n");
}

twinfm.previewer({
  extensions: ["har"],
  preview: function (file) {
    if (file.size > 100 * 1024 * 1024) return null;
    var s = harPreview(twinfm.fs.readText(file.path));
    return s === null ? null : { text: s };
  }
});
