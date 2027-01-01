'use strict';

const assert = require('node:assert/strict');
const {execFileSync} = require('node:child_process');
const {mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} = require('node:fs');
const {tmpdir} = require('node:os');
const {join} = require('node:path');
const {test} = require('node:test');
const {Manifest} = require('release-please');
const {useReleaseRange, maintainReleasePr} = require('./run.cjs');

const config = JSON.parse(readFileSync(join(__dirname, '../../..', 'release-please-config.json')));

function fixture(t, message = 'refactor!: move public modules (#1811)', version = '1.3.0') {
  const cwd = mkdtempSync(join(tmpdir(), 'raes-release-range-'));
  t.after(() => rmSync(cwd, {recursive: true, force: true}));
  const git = (...args) => execFileSync('git', args, {cwd, encoding: 'utf8'}).trim();
  git('init', '-q', '-b', 'main');
  git('config', 'core.hooksPath', '/dev/null');
  git('config', 'commit.gpgsign', 'false');
  git('config', 'tag.gpgsign', 'false');
  git('config', 'user.email', 'test@example.invalid');
  git('config', 'user.name', 'Release Test');
  function commit(message, date) {
    execFileSync('git', ['commit', '-q', '--allow-empty', '-m', message], {
      cwd, env: {...process.env, GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date},
    });
    return git('rev-parse', 'HEAD');
  }
  const initial = commit('fix: previous release content', '2026-10-30T00:00:00Z');
  git('checkout', '-q', '-b', 'dev');
  const breaking = commit(message, '2026-11-01T00:18:06Z');
  git('checkout', '-q', 'main');
  const base = commit(`chore(main): release ${version}`, '2026-11-01T00:18:34Z');
  git('tag', `implementations/go/v${version}`);
  git('merge', '-q', '--no-ff', 'dev', '-m', 'Merge pull request #1824 from example/dev');
  const head = git('rev-parse', 'HEAD');
  git('remote', 'add', 'origin', cwd);
  writeFileSync(join(cwd, '.release-please-manifest.json'), JSON.stringify({'.': version}));
  const object = sha => ({sha, message: git('show', '-s', '--format=%B', sha), files: ['source.py']});
  const commits = [head, base, breaking, initial].map(object);
  const github = {
    repository: {owner: 'example', repo: 'raes', defaultBranch: 'main'},
    async *mergeCommitIterator() { yield* commits; },
    async *releaseIterator() { yield {tagName: `implementations/go/v${version}`, sha: base, notes: ''}; },
    async *tagIterator() { yield {name: `implementations/go/v${version}`, sha: base}; },
    async getFileJson(path) { return path === 'release-please-config.json' ? config : {'.': version}; },
    async getFileContentsOnBranch(path) {
      const contents = path === 'release-please-config.json' ? config : {'.': version};
      return {parsedContent: JSON.stringify(contents)};
    },
    async findFilesByFilenameAndRef() { return []; },
  };
  return {cwd, head, base, breaking, initial, commits, github, git, commit};
}

async function candidates(github) {
  const manifest = await Manifest.fromManifest(github, 'main');
  return manifest.buildPullRequests();
}

test('older-dated breaking refactor produces a major release and breaking notes', async t => {
  const f = fixture(t);
  assert.deepEqual(await candidates(f.github), [], 'upstream chronological scan reproduces #1841');
  useReleaseRange(f.github, f.cwd, '1.3.0', f.head);
  const [candidate] = await candidates(f.github);
  assert.equal(candidate.version.toString(), '2.0.0');
  assert.match(candidate.body.toString(), /BREAKING CHANGES/);
  assert.match(candidate.body.toString(), /move public modules/);
  assert.match(candidate.body.toString(), /1811/);
  assert.doesNotMatch(candidate.body.toString(), /previous release content/);
});

for (const [message, version] of [
  ['feat: add a feature', '1.4.0'],
  ['fix: fix a defect', '1.3.1'],
  ['refactor: rearrange internals', undefined],
  ['perf: make a path faster', '1.3.1'],
  ['docs: improve the guide', undefined],
  ['chore: change internals', undefined],
  ['test: add a case', undefined],
  ['ci: change a workflow', undefined],
  ['build: change the build', undefined],
  ['style: format the code', undefined],
  ['chore: change internals\n\nBREAKING CHANGE: remove public modules', '2.0.0'],
]) {
  test(`ancestry range preserves classification of ${message.split('\n')[0]}`, async t => {
    const f = fixture(t, message);
    useReleaseRange(f.github, f.cwd, '1.3.0', f.head);
    const result = await candidates(f.github);
    assert.equal(result[0]?.version.toString(), version);
  });
}

for (const [message, version] of [
  ['refactor!: move public modules', '0.14.0'],
  ['chore: change internals\n\nBREAKING CHANGE: remove public modules', '0.14.0'],
  ['feat: add a feature', '0.14.0'],
  ['fix: fix a defect', '0.13.1'],
  ['docs: improve the guide', undefined],
]) {
  test(`pre-1.0 ${message.split('\n')[0]} from 0.13.0 does not bump major`, async t => {
    const f = fixture(t, message, '0.13.0');
    useReleaseRange(f.github, f.cwd, '0.13.0', f.head);
    const result = await candidates(f.github);
    assert.equal(result[0]?.version.toString(), version);
  });
}

test('missing API commits fail before any commit is yielded', async t => {
  const f = fixture(t);
  f.commits.splice(2, 1);
  useReleaseRange(f.github, f.cwd, '1.3.0', f.head);
  const iterator = f.github.mergeCommitIterator('main');
  await assert.rejects(iterator.next(), /Incomplete release history/);
});

test('PR overrides and metadata survive and released ancestors are excluded', async t => {
  const f = fixture(t);
  f.commits[2].pullRequest = {body: 'BEGIN_COMMIT_OVERRIDE\nfeat!: replace API\nEND_COMMIT_OVERRIDE'};
  useReleaseRange(f.github, f.cwd, '1.3.0', f.head);
  const result = await Array.fromAsync(f.github.mergeCommitIterator('main'));
  assert.deepEqual(result.map(commit => commit.sha), [f.head, f.breaking, f.base]);
  assert.equal(result[1], f.commits[2]);
  assert.equal((await candidates(f.github))[0].version.toString(), '2.0.0');
});

// A merged release that did not publish has no tag. Its successor starts after the release commit.
test('an unpublished release does not stop the next release PR', async t => {
  const f = fixture(t, 'feat: add SDL authoring', '0.16.0');
  f.git('tag', '-d', 'implementations/go/v0.16.0');
  f.git('add', '.release-please-manifest.json');
  const release = f.commit('chore(main): release 0.16.0', '2026-11-02T00:00:00Z');
  const repair = f.commit('fix: repair the release workflow', '2026-11-03T00:00:00Z');
  f.commits.unshift(...[repair, release].map(sha => ({sha, message: f.git('show', '-s', '--format=%B', sha), files: ['source.py']})));
  f.github.releaseIterator = async function* () {};
  f.github.tagIterator = async function* () {};
  f.github.createPullRequest = f.github.updatePullRequest = async () => {};
  let proposed;
  t.mock.method(Manifest.prototype, 'createPullRequests', async function () { proposed = await this.buildPullRequests(); });
  await maintainReleasePr(f.github, f.cwd, repair);
  assert.equal(proposed.length, 1);
  assert.equal(proposed[0].version.toString(), '0.16.1');
  assert.match(proposed[0].body.toString(), /repair the release workflow/);
  assert.doesNotMatch(proposed[0].body.toString(), /add SDL authoring/);
});

test('an unpublished release range needs the commit that set the version', async t => {
  const f = fixture(t, 'feat: add SDL authoring', '0.16.0');
  f.git('tag', '-d', 'implementations/go/v0.16.0');
  assert.throws(() => useReleaseRange(f.github, f.cwd, '0.16.0', f.head), /release commit/);
  f.git('add', '.release-please-manifest.json');
  const release = f.commit('chore(main): release 0.16.0', '2026-11-02T00:00:00Z');
  assert.throws(() => useReleaseRange(f.github, f.cwd, '0.17.0', release), /release commit/);
});

test('missing tags and an insufficient search depth fail closed', async t => {
  const f = fixture(t);
  assert.throws(() => useReleaseRange(f.github, f.cwd, '1.2.0', f.head));
  useReleaseRange(f.github, f.cwd, '1.3.0', f.head);
  await assert.rejects(f.github.mergeCommitIterator('main', {maxResults: 1}).next(), /search depth/);
});


test('invalid version, SHA, branch, and a non-ancestor tag are refused', async t => {
  const f = fixture(t);
  assert.throws(() => useReleaseRange(f.github, f.cwd, '1.3.0;bad', f.head), /stable manifest/);
  assert.throws(() => useReleaseRange(f.github, f.cwd, '1.3.0', '--all'), /exact head/);
  assert.throws(() => useReleaseRange(f.github, f.cwd, '1.3.0', f.breaking));
  useReleaseRange(f.github, f.cwd, '1.3.0', f.head);
  await assert.rejects(f.github.mergeCommitIterator('dev').next(), /bound to main/);
});

test('an empty ancestry range contains only the release boundary', async t => {
  const f = fixture(t);
  useReleaseRange(f.github, f.cwd, '1.3.0', f.base);
  assert.deepEqual((await Array.fromAsync(f.github.mergeCommitIterator('main'))).map(c => c.sha), [f.base]);
});

for (const moved of [false, true]) {
  test(`release PR writes recheck main (advanced=${moved})`, async t => {
    const f = fixture(t);
    let writes = 0;
    f.github.createPullRequest = async () => { writes++; };
    f.github.updatePullRequest = async () => { writes++; };
    t.mock.method(Manifest, 'fromManifest', async () => ({
      repositoryConfig: {'.': {}}, releasedVersions: {'.': {toString: () => '1.3.0'}},
      async createPullRequests() {
        if (moved) f.commit('fix: subsequent push', '2026-11-03T00:00:00Z');
        await f.github.createPullRequest();
        await f.github.updatePullRequest();
      },
    }));
    if (moved) await assert.rejects(maintainReleasePr(f.github, f.cwd, f.head), /Main advanced/);
    else await maintainReleasePr(f.github, f.cwd, f.head);
    assert.equal(writes, moved ? 0 : 2);
  });
}

test('a moved main and mismatched manifest fail before release PR maintenance', async t => {
  const f = fixture(t);
  await assert.rejects(maintainReleasePr(f.github, f.cwd, f.base), /Main advanced/);
  t.mock.method(Manifest, 'fromManifest', async () => ({
    repositoryConfig: {'other': {}}, releasedVersions: {},
  }));
  await assert.rejects(maintainReleasePr(f.github, f.cwd, f.head), /single root package/);
});

test('the Python tags and releases do not start a Go release range', async t => {
  const f = fixture(t, 'feat: add SDL authoring', '0.16.0');
  f.git('tag', 'v0.17.0', f.head);
  f.git('tag', 'v12.0.0', f.head);
  assert.throws(() => useReleaseRange(f.github, f.cwd, '0.17.0', f.head));
  assert.throws(() => useReleaseRange(f.github, f.cwd, '12.0.0', f.head), /module version/);
  const releases = f.github.releaseIterator;
  f.github.releaseIterator = async function* () { yield {tagName: 'v0.17.0', sha: f.head, notes: ''}; yield* releases(); };
  useReleaseRange(f.github, f.cwd, '0.16.0', f.head);
  const [candidate] = await candidates(f.github);
  assert.equal(candidate.version.toString(), '0.17.0');
});

test('the module tag waits for admission', () => {
  assert.equal(config.draft, true);
  assert.equal(config['force-tag-creation'], false, 'a module tag must not publish the source before admission');
});

test('the first runtime release is 0.1.0 and starts at the extraction boundary', async t => {
  const f = fixture(t, 'refactor!: replace the Python implementation');
  assert.equal(config['bootstrap-sha'], '31b5e95279589756b47a791283fce17c54533e2a');
  const first = {...config, 'bootstrap-sha': f.initial};
  f.git('tag', '-d', 'implementations/go/v1.3.0');
  writeFileSync(join(f.cwd, 'release-please-config.json'), JSON.stringify(first));
  writeFileSync(join(f.cwd, '.release-please-manifest.json'), '{}');
  const contents = path => path === 'release-please-config.json' ? first : {};
  f.github.getFileJson = async path => contents(path);
  f.github.getFileContentsOnBranch = async path => ({parsedContent: JSON.stringify(contents(path))});
  f.github.releaseIterator = async function* () { yield {tagName: 'v0.15.0', sha: f.initial, notes: ''}; };
  f.github.tagIterator = async function* () { yield {name: 'v0.15.0', sha: f.initial}; };
  f.github.createPullRequest = f.github.updatePullRequest = async () => {};
  let proposed;
  t.mock.method(Manifest.prototype, 'createPullRequests', async function () { proposed = await this.buildPullRequests(); });
  await maintainReleasePr(f.github, f.cwd, f.head);
  assert.equal(proposed.length, 1);
  assert.equal(proposed[0].version.toString(), '0.1.0');
  assert.match(proposed[0].body.toString(), /replace the Python implementation/);
  assert.doesNotMatch(proposed[0].body.toString(), /previous release content/);
  const paths = proposed[0].updates.map(update => update.path).sort();
  assert.deepEqual(paths, ['.release-please-manifest.json', 'CHANGELOG.md']);
});

test('the first release needs its reviewed bootstrap commit', async t => {
  const f = fixture(t);
  writeFileSync(join(f.cwd, 'release-please-config.json'), '{}');
  writeFileSync(join(f.cwd, '.release-please-manifest.json'), '{}');
  await assert.rejects(maintainReleasePr(f.github, f.cwd, f.head), /reviewed bootstrap SHA/);
});
