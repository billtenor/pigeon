import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import test from "node:test";
import { AUTHORIZATION_MESSAGE, OWNER_INSTRUCTIONS, PROTECTED_FILES, failureDescription, failureLines, isProtected, protectedChanges, refreshGuard } from "./ci-change-guard.mjs";

const changed = (filename, status = "modified", extra = {}) => ({ filename, status, ...extra });
const sha = c => c.repeat(40);

test("CI files are protected while product files are not", () => {
  for (const filename of [...PROTECTED_FILES, ".github/workflows/future.yml", ".github/CODEOWNERS", "scripts/ci/helper.mjs"]) {
    assert.deepEqual(protectedChanges([changed(filename)]), [filename], filename);
  }
  assert.deepEqual(protectedChanges([changed("internal/app/run.go"), changed("test/sshd/Dockerfile"), changed("README.md")]), []);
});

test("added, removed and both sides of a rename count", () => {
  for (const status of ["added", "removed", "modified"]) {
    assert.deepEqual(protectedChanges([changed(".github/workflows/ci.yml", status)]), [".github/workflows/ci.yml"]);
  }
  assert.deepEqual(protectedChanges([changed("docs/x.txt", "renamed", { previous_filename: ".github/workflows/ci.yml" })]), [".github/workflows/ci.yml"]);
  assert.deepEqual(protectedChanges([changed(".github/workflows/new.yml", "renamed", { previous_filename: "docs/x.txt" })]), [".github/workflows/new.yml"]);
  assert.throws(() => protectedChanges([changed("docs/new.txt", "renamed")]), /Invalid PR file path/);
  assert.throws(() => protectedChanges([changed("../x")]), /Invalid PR file path/);
  assert.throws(() => protectedChanges([changed("x", "weird")]), /Invalid PR file status/);
});

test("failure output names every file safely and fits the status description", () => {
  const paths = [".github/workflows/ci.yml", "scripts/ci/a.mjs"];
  const output = failureLines(paths).join("\n");
  for (const path of paths) assert(output.includes(JSON.stringify(path)));
  assert(output.includes(AUTHORIZATION_MESSAGE) && output.includes(OWNER_INSTRUCTIONS));
  assert(failureDescription([paths[0]]).includes(paths[0]));
  const many = Array.from({ length: 50 }, (_, n) => `.github/workflows/${n}-${"a".repeat(40)}.yml`);
  many.push(".github/workflows/a\n::error::forged.yml");
  const lines = failureLines(many);
  assert(lines.every(line => !line.includes("\n") && !line.startsWith("::")));
  assert.match(failureDescription(many), /^51 CI files changed/);
  assert(failureDescription(many).length <= 140);
});

test("every scripts/ci entrypoint used by a workflow is protected", async () => {
  for (const file of await readdir(".github/workflows")) {
    const source = await readFile(`.github/workflows/${file}`, "utf8");
    for (const match of source.matchAll(/scripts\/ci\/[a-zA-Z0-9_/.-]+\.mjs/g)) assert(isProtected(match[0]), match[0]);
  }
});

test("the guard workflow runs trusted code from main only", async () => {
  const text = await readFile(".github/workflows/ci-change-guard.yml", "utf8");
  assert.match(text, /pull_request_target:/);
  assert.match(text, /ref: refs\/heads\/main/);
  assert.match(text, /persist-credentials: false/);
  assert.match(text, /statuses: write/);
  assert.doesNotMatch(text, /github\.event\.pull_request\.head/);
  assert.doesNotMatch(text, /npm (ci|install)/);
});

function fakeApi(pulls, files) {
  const statuses = [];
  return {
    statuses,
    async request(path, options = {}) {
      if (path === "") return { full_name: "billtenor/pigeon", default_branch: "main" };
      if (options.method === "POST") { statuses.push({ sha: path.split("/").pop(), ...options.body }); return {}; }
      let m = path.match(/^\/pulls\/(\d+)$/);
      if (m) return pulls.find(p => p.number === Number(m[1]));
      m = path.match(/^\/pulls\/(\d+)\/files\?per_page=100&page=1$/);
      if (m) return files[m[1]];
      throw new Error(`unexpected ${path}`);
    },
    async list() { return pulls; }
  };
}

test("refresh publishes pending first, then success or failure per PR", async () => {
  const pr = (number, c, n) => ({ number, state: "open", head: { sha: sha(c) }, base: { sha: sha("0"), ref: "main" }, changed_files: n });
  const api = fakeApi([pr(1, "a", 1), pr(2, "b", 2)], {
    1: [changed("internal/app/run.go")],
    2: [changed("README.md"), changed(".github/workflows/ci.yml")]
  });
  const reports = await refreshGuard(api, { publish: true, log: () => {} });
  assert.deepEqual(reports.map(r => [r.number, r.state]), [[1, "success"], [2, "failure"]]);
  assert.deepEqual(api.statuses.slice(0, 2).map(s => s.state), ["pending", "pending"]);
  const final = Object.fromEntries(api.statuses.map(s => [s.sha, s.state]));
  assert.deepEqual(final, { [sha("a")]: "success", [sha("b")]: "failure" });
  assert(api.statuses.every(s => s.context === "CI change guard"));
});

test("an incomplete file list becomes an error status, never success", async () => {
  const api = fakeApi([{ number: 3, state: "open", head: { sha: sha("c") }, base: { sha: sha("0"), ref: "main" }, changed_files: 2 }],
    { 3: [changed("README.md")] });
  const reports = await refreshGuard(api, { publish: true, log: () => {} });
  assert.equal(reports[0].state, "error");
  assert.equal(api.statuses.at(-1).state, "error");
});
