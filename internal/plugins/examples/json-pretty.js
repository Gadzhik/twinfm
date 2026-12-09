// JSON preview: pretty-prints .json files (sorted, indented).
twinfm.plugin({ name: "JSON pretty", version: "1.0", description: "Indents .json files in the preview" });

twinfm.previewer({
  extensions: ["json", "geojson"],
  preview: function (file) {
    if (file.size > 5 * 1024 * 1024) return null; // let TwinFM show big files itself
    try {
      return { text: JSON.stringify(JSON.parse(twinfm.fs.readText(file.path)), null, 2) };
    } catch (e) {
      return { text: "Invalid JSON: " + e.message + "\n\n" + twinfm.fs.readText(file.path) };
    }
  }
});
