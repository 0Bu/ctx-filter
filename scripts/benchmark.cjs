#!/usr/bin/env node
// Run a built binary on synthetic logs. No downloads or inherited credentials.
"use strict";
const { spawnSync } = require("node:child_process");
const { mkdtempSync, rmSync, writeFileSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join, resolve } = require("node:path");

const [binary, option] = process.argv.slice(2);
if (!binary || (option && option !== "--tokens") || process.argv.length > 4) {
  console.error("Usage: node scripts/benchmark.cjs ./ctx [--tokens]");
  process.exit(2);
}
const encoder = option ? require("js-tiktoken").getEncoding("o200k_base") : null;
const size = encoder ? s => encoder.encode(s).length : Buffer.byteLength;
const lines = (n, line) => Array.from({ length: n }, (_, i) => line(i + 1) + "\n").join("");
const progress = n => lines(n, i => "[" + i + "/" + n + "] Building CXX object foo/file" + i + ".o");
const codes = lines(130, i => "ERROR code=E" + i);
const passes = lines(180, i => "=== RUN   TestItem" + i + "\n--- PASS: TestItem" + i + " (0.01s)");
const jsonLog = lines(180, i => JSON.stringify({ Action: "pass", Test: "TestItem" + i }));
const jsonError = JSON.stringify({ Action: "fail", Test: "TestInvoice" });
const failure = "src/order.go:73:4: error: missing return";
const fatal = "fatal: detected dubious ownership in repository at '/opt/app'";
const cases = [
  ["concise", "ok  example.test/pkg\n", ["ok  example.test/pkg"]],
  ["compile", progress(500) + failure + "\n", [failure]],
  ["git", progress(125) + fatal + "\n", [fatal]],
  ["pytest", lines(250, i => "tests/test_store.py::test_ok_" + i + " PASSED [ 50%]") +
    "tests/test_store.py:41: AssertionError: currency mismatch\n1 failed, 250 passed\n",
    ["tests/test_store.py:41: AssertionError: currency mismatch", "1 failed, 250 passed"]],
  ["go", passes + "    order_test.go:71: invoice amount mismatch\n--- FAIL: TestInvoice (0.01s)\nFAIL\n",
    ["    order_test.go:71: invoice amount mismatch", "--- FAIL: TestInvoice (0.01s)", "FAIL"]],
  ["go-json", jsonLog + jsonError + "\n", [jsonError]],
  ["distinct", codes, codes.trimEnd().split("\n")],
  ["oversize", failure + "\n" + progress(69000) + "make: *** [all] Error 2\n",
    [failure, "make: *** [all] Error 2"]],
];

const state = mkdtempSync(join(tmpdir(), "ctx-benchmark-"));
try {
  const env = { HOME: state, CTX_FILTER_STATE_DIR: state, CTX_FILTER_LANG: "en", CTX_FILTER_CACHE: "0" };
  console.log("case\tunit\tin\tout\treduction\tmarkers\tstatus");
  for (const [name, raw, expected] of cases) {
    const path = join(state, name + ".log");
    writeFileSync(path, raw);
    const result = spawnSync(resolve(binary), ["--local-only", "log", path], {
      env, encoding: "utf8", timeout: 30000, maxBuffer: 4 * 1024 * 1024,
    });
    if (result.error) throw result.error;
    if (result.status !== 0) throw new Error(name + " failed: " + result.stderr);
    const output = result.stdout;
    const retained = new Set(output.split("\n"));
    const missing = expected.filter(line => !retained.has(line));
    const before = size(raw);
    const after = size(output);
    // Guard both quality and accidental fallback to unfiltered output.
    const validSize = ["concise", "go-json"].includes(name) ? output === raw :
      name === "distinct" || Buffer.byteLength(output) < Buffer.byteLength(raw);
    const ok = validSize && missing.length === 0;
    console.log([name, encoder ? "o200k_base" : "bytes", before, after,
      (100 - 100 * after / before).toFixed(2) + "%",
      (expected.length - missing.length) + "/" + expected.length, ok ? "PASS" : "FAIL"].join("\t"));
    if (!ok) {
      if (missing.length) console.error("First missing line:", missing[0]);
      process.exitCode = 1;
    }
  }
} finally {
  rmSync(state, { recursive: true, force: true });
}
