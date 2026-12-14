# TwinFM plugins

A plugin is a JavaScript file in the plugin folder:

`{{DIR}}`

Every `*.js` file there is loaded at start and with **Plugins → Reload plugins** (or **R** in **Plugins → Manage plugins**). Plugins run inside TwinFM: nothing has to be installed. The language is modern JavaScript (ES5 with most of ES6: `let`, `const`, arrow functions, template strings, classes); there is no `require`, no DOM and no network access.

## A first plugin

```js
twinfm.plugin({ name: "Hello", version: "1.0", description: "Says hello" });

twinfm.command({
  id: "hello",
  title: "Say hello",
  keys: "Ctrl+Alt+H",
  run: function (ctx) {
    twinfm.message("Selected: " + ctx.panel.selected.length + " item(s)");
  }
});
```

Save it as `hello.js`, reload, and **Say hello** appears in the **Plugins** menu with its hotkey. Built-in hotkeys win when a key is already taken; plugin commands are listed in **Commands → Configure hotkeys…** (group *Plugins*), where their keys can be changed.

## Registering

| Function | What it does |
|---|---|
| `twinfm.plugin({name, version, description})` | Name and version shown in the plugin manager |
| `twinfm.command({id, title, keys, run(ctx)})` | Adds a command to the Plugins menu; `keys` like `"Ctrl+Alt+W"` or `"Ctrl+1, F12"` |
| `twinfm.previewer({extensions, preview(file)})` | Previews files with these extensions in quick view (Ctrl+Q) and F3 |

`run` gets `ctx.panel` (the active panel) and `ctx.other` (the other one), each:

| Field | Meaning |
|---|---|
| `dir` | Folder shown in the panel |
| `local` | `true` for local folders; otherwise paths are addresses like `sftp://host/dir` and `twinfm.fs` cannot open them |
| `cursor` | Full path of the item under the cursor (`""` on `..`) |
| `selected` | Full paths of the selected items, or the cursor item when nothing is selected |
| `files` | Every item: `{name, path, size, isDir, modTime}` (`modTime`: milliseconds, use `new Date(modTime)`) |

`preview(file)` gets `{path, name, ext, size}` (a local path: remote files are downloaded first) and returns one of:

- a string: shown as plain text;
- `{ text: "…" }` or `{ markdown: "…" }` (tables, headings, code…);
- `{ image: "/path/to/picture.png" }` or `{ imageBase64: "…" }`, optionally with `text` or `markdown` shown below;
- `null`: the plugin declines, TwinFM shows the file as usual.

F3 opens on the plugin's view; **T** shows the text, **H** the hex dump, **P** the plugin view again. A preview that runs longer than 10 seconds is stopped.

## Interface

| Function | |
|---|---|
| `twinfm.message(text, title?)` | Message box (waits until closed) |
| `twinfm.confirm(text)` | OK / Cancel → `true` / `false` |
| `twinfm.prompt(label, default?)` | Asks for text → string, or `null` when cancelled |
| `twinfm.showText(title, text)` | Shows text in the other panel |
| `twinfm.showMarkdown(title, markdown)` | Shows rendered Markdown in the other panel |
| `twinfm.status(text)` | Short note in the panel's status line |
| `twinfm.setClipboard(text)` | Copies text |
| `twinfm.refresh()` | Rereads both panels (and waits until they are listed) |
| `twinfm.navigate(path)` | Opens a folder in the active panel, or the folder of a file with the cursor on it |
| `twinfm.select(names)` | Selects these names (or paths) in the active panel |
| `twinfm.panel()`, `twinfm.otherPanel()` | Fresh panel state, as in `ctx` |

## Files and programs

| Function | |
|---|---|
| `twinfm.fs.readText(path)`, `twinfm.fs.readBase64(path)` | Reads a file |
| `twinfm.fs.writeText(path, text)` | Writes a file |
| `twinfm.fs.exists(path)`, `twinfm.fs.stat(path)` | `stat` → `{name, path, size, isDir, modTime}` |
| `twinfm.fs.list(dir)` | Folder contents |
| `twinfm.fs.mkdir(path)`, `rename(from, to)`, `remove(path)` | `remove` deletes files and empty folders only |
| `twinfm.path.join(...)`, `base(p)`, `dir(p)`, `ext(p)`, `sep` | Paths for this system |
| `twinfm.exec(program, args, {dir, stdin})` | Runs a program and waits → `{code, stdout, stderr}` |
| `twinfm.os` | `"linux"`, `"windows"`, `"darwin"` |
| `console.log(...)` | Writes to the plugin's log (**Log** in the plugin manager) |

Errors are thrown as JavaScript exceptions (`try { … } catch (e) { e.message }`); an error that leaves `run` is shown in a message box and written to the log.

## Tips

- Commands run in the background, so a slow command does not freeze the window; dialogs wait for the answer.
- Use `ctx.panel.local` before touching files: remote panels give addresses, not paths.
- **Examples** in the plugin manager adds plugins to copy from: CSV and JSON previews, a .env preview with the secrets hidden, a log summary, subtitles, a HAR network log, file tools and developer tools (TODO list, VS Code, line endings).
- Markdown a preview or `showMarkdown` gets from a file is shown as Markdown: a picture in it (`![x](https://…)`) would be fetched from that site. Show others' text with `text`, or break `](` and `<` in it (see the CSV example).
