// .env preview: the variables of a .env file with the secrets hidden, so
// the file can be looked at (or its screen shared) without showing them.
// T in F3 still shows the file as it is.
twinfm.plugin({ name: ".env preview", version: "1.0", description: "Shows .env files with passwords, tokens and keys hidden" });

// names that hold a secret: API_KEY, DB_PASSWORD, GITHUB_TOKEN, AUTH_SECRET…
var secretName = /(SECRET|TOKEN|PASSW|PWD|PASS$|API_?KEY|PRIVATE|CREDENTIAL|AUTH|SALT|SIGNING|ENCRYPT|_KEY$|^KEY$|DSN|COOKIE|SESSION)/i;
// values that are a secret whatever the name: a private key, a known token form
var secretValue = /^(-----BEGIN|sk-|sk_live_|rk_live_|ghp_|gho_|github_pat_|glpat-|xox[abprs]-|AKIA[0-9A-Z]{16}|AIza|eyJ[A-Za-z0-9_-]+\.)/;

function unquote(v) {
  v = v.trim();
  if (v.length >= 2 && (v[0] === '"' || v[0] === "'") && v[v.length - 1] === v[0]) return v.slice(1, -1);
  var hash = v.indexOf(" #"); // an unquoted value ends at a comment
  return hash >= 0 ? v.slice(0, hash).trim() : v;
}

function hidden(v) { return v === "" ? "(empty)" : "•••••••• (" + v.length + " characters)"; }

// mask hides what is secret in a value; a URL keeps all but its password
function mask(name, v) {
  if (secretName.test(name) || secretValue.test(v)) {
    var u = v.match(/^([a-z][a-z0-9+.-]*:\/\/[^:\/@]*:)([^@]*)(@.*)$/i);
    return u ? u[1] + "••••••••" + u[3] : hidden(v);
  }
  var cred = v.match(/^([a-z][a-z0-9+.-]*:\/\/[^:\/@]*:)([^@]+)(@.*)$/i); // postgres://user:pw@host
  return cred ? cred[1] + "••••••••" + cred[3] : v;
}

function envPreview(text) {
  var out = [], vars = 0, secrets = 0, width = 0, rows = [];
  text.split(/\r?\n/).forEach(function (line) {
    var t = line.trim();
    if (t === "" || t[0] === "#") { rows.push({ comment: line }); return; }
    var m = t.match(/^(?:export\s+)?([A-Za-z_][A-Za-z0-9_.-]*)\s*=\s*(.*)$/);
    if (!m) { rows.push({ comment: "? " + line }); return; }
    var v = unquote(m[2]), shown = mask(m[1], v);
    vars++;
    if (shown !== v) secrets++;
    width = Math.max(width, m[1].length);
    rows.push({ name: m[1], value: shown });
  });
  rows.forEach(function (r) {
    if (r.comment !== undefined) out.push(r.comment);
    else out.push(r.name + new Array(width - r.name.length + 2).join(" ") + "= " + r.value);
  });
  return vars + " variables, " + secrets + " hidden (T shows the file as it is)\n\n" + out.join("\n");
}

twinfm.previewer({
  // ".env", and ".env.local", "prod.env"…
  extensions: ["env", "env.local", "env.example", "env.sample", "env.development", "env.production", "env.staging", "env.test"],
  preview: function (file) {
    if (file.size > 2 * 1024 * 1024) return null;
    return { text: envPreview(twinfm.fs.readText(file.path)) };
  }
});
