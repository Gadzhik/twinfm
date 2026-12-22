# Test files

- `vbaProject.bin`: the VBA project from excelize's tests
  (github.com/xuri/excelize, `test/vbaProject.bin`, v2.11.1), under the
  BSD 3-Clause licence in `vbaProject.LICENSE`. Its macros only add up
  cells.
- `macro.ods`, `hidden.xls`, `t.doc`, `big.doc`: made with LibreOffice 26.8. The
  Basic macro of `macro.ods` is never run; it names `Shell("calc.exe")`
  for the scanner to find.
- `js-objstm.pdf`, `hexed.pdf`, `plain.pdf`: written by hand; qpdf 12
  packed `js-objstm.pdf` into object streams. Their JavaScript is `var x = 1; app.alert(x);`.
