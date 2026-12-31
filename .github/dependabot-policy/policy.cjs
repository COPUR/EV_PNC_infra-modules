'use strict';

const AUTO = 'dependabot-policy';
const CALLER = '.github/workflows/dependabot-automerge.yml';
const PATCH = 'version-update:semver-patch';
const MINOR = 'version-update:semver-minor';
const MAJOR = 'version-update:semver-major';
const BT = String.fromCharCode(96);

function unquote(s) {
  s = String(s ?? '').trim();
  if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'"))) return s.slice(1, -1);
  return s;
}
function parseVersion(s) {
  const m = String(s ?? '').trim().replace(/-(jre|android)$/, '').match(/^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:\.(\d+))?(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/);
  if (!m) return null;
  return { n: [m[1], m[2] || '0', m[3] || '0', m[4] || '0'].map(Number), pre: m[5] || '' };
}
function compare(a, b) {
  for (let i = 0; i < 4; i++) if (a.n[i] !== b.n[i]) return a.n[i] < b.n[i] ? -1 : 1;
  if (a.pre === b.pre) return 0;
  if (!a.pre) return 1;
  if (!b.pre) return -1;
  return a.pre < b.pre ? -1 : 1;
}
function computedType(prev, next) {
  const a = parseVersion(prev), b = parseVersion(next);
  if (!a || !b) return '';
  if (a.n[0] !== b.n[0]) return MAJOR;
  if (a.n[1] !== b.n[1]) return MINOR;
  return PATCH;
}
function commitMetadata(message) {
  const text = String(message || '').replace(/\r\n/g, '\n');
  const blocks = [...text.matchAll(/^---\n(updated-dependencies:\n[\s\S]*?)\n\.\.\.(?:\n|$)/gm)];
  const deps = [];
  const map = {
    'dependency-name': 'dependencyName',
    'dependency-version': 'newVersion',
    'dependency-type': 'dependencyType',
    'update-type': 'updateType'
  };
  for (const block of blocks) {
    let current = null;
    for (const line of block[1].split('\n')) {
      const m = line.match(/^(?:-\s+|\s+)(dependency-name|dependency-version|dependency-type|update-type|dependency-group):\s*(.*)$/);
      if (!m) continue;
      if (line.startsWith('-')) { current = {}; deps.push(current); }
      if (current && map[m[1]]) current[map[m[1]]] = unquote(m[2]);
    }
  }
  const suffix = /\s+\*\*This update includes (?:a security fix|security fixes)\.\*\*$/;
  for (const d of deps) {
    d.prevVersion = '';
    d.security = false;
    for (const raw of text.split('\n')) {
      const secure = suffix.test(raw);
      const line = raw.replace(suffix, '');
      let m = null;
      if (deps.length === 1) m = line.match(/^(?:[A-Za-z]+(?:\([^)]*\))?!?:\s*)?Bumps .+? from (\S+) to (\S+)\.$/);
      const prefix = 'Updates ' + BT + d.dependencyName + BT;
      if (!m && line.startsWith(prefix)) m = line.slice(prefix.length).match(/^ from (\S+) to (\S+)$/);
      if (m) {
        d.prevVersion = m[1];
        if (!d.newVersion) d.newVersion = m[2];
        d.security = d.security || secure;
      }
    }
    if (!d.updateType) d.updateType = computedType(d.prevVersion, d.newVersion);
  }
  return deps;
}
function verifiedCommits(commits, pr) {
  return Array.isArray(commits) && commits.length > 0 &&
    commits.length === pr.commits && commits[commits.length - 1].sha === pr.head.sha &&
    commits.every(c => c.author?.login === 'dependabot[bot]' && c.commit?.verification?.verified === true);
}
function combine(fetched, commits) {
  const all = [];
  for (const c of commits) {
    const parsed = commitMetadata(c.commit.message);
    if (!parsed.length) return [];
    all.push(...parsed);
  }
  if (fetched === null) return all;
  if (!Array.isArray(fetched) || !fetched.length) return [];
  const result = fetched.map(d => {
    const matches = all.filter(x => x.dependencyName === d.dependencyName &&
      (!d.newVersion || !x.newVersion || String(x.newVersion) === String(d.newVersion)));
    const extra = matches[matches.length - 1] || {};
    return {
      ...d,
      prevVersion: d.prevVersion || extra.prevVersion || '',
      newVersion: d.newVersion || extra.newVersion || '',
      security: Boolean(extra.security)
    };
  });
  // fetch-metadata reads only the first commit; include any later Dependabot commits.
  for (const d of all) {
    if (!result.some(x => x.dependencyName === d.dependencyName &&
      String(x.newVersion || '') === String(d.newVersion || ''))) result.push(d);
  }
  // Preserve major classifications even if version strings differ.
  for (const d of all) if (d.updateType === MAJOR) result.push(d);
  return result;
}
const ECOSYSTEMS = {
  maven: 'maven', gradle: 'maven', npm_and_yarn: 'npm', npm: 'npm',
  gomod: 'go', pip: 'pip', uv: 'pip', bundler: 'rubygems',
  composer: 'composer', nuget: 'nuget', cargo: 'rust',
  github_actions: 'actions', pub: 'pub', swift: 'swift', hex: 'erlang', mix: 'erlang'
};
async function classify(deps, advisoryLookup) {
  if (!Array.isArray(deps) || !deps.length) return { decision: 'manual', reason: 'No verified dependency metadata.' };
  for (const d of deps) {
    if (d.updateType === MAJOR || computedType(d.prevVersion, d.newVersion) === MAJOR) {
      return { decision: 'major', reason: 'Major update requires a card for the family chief.' };
    }
  }
  for (const d of deps) {
    const next = parseVersion(d.newVersion);
    const prev = d.prevVersion ? parseVersion(d.prevVersion) : null;
    if (next?.pre || (d.prevVersion && !prev) || (d.newVersion && !next)) {
      return { decision: 'manual', reason: 'Prerelease or unrecognized version.' };
    }
    if (prev && next && compare(next, prev) < 0) return { decision: 'manual', reason: 'Dependency downgrade.' };
    if (d.updateType === PATCH) continue;
    if (d.updateType === MINOR) {
      if (d.security) continue;
      if (advisoryLookup && d.prevVersion && d.newVersion && await advisoryLookup(d)) continue;
    }
    return { decision: 'manual', reason: 'Update is not exclusively patch or security updates.' };
  }
  return { decision: 'eligible', reason: 'Only patch and security updates.' };
}
function latestBy(items, key) {
  const map = new Map();
  for (const x of items) {
    const k = key(x);
    if (!map.has(k) || x.id > map.get(k).id) map.set(k, x);
  }
  return [...map.values()];
}
function evaluateChecks({ runs, checks, statuses, required, expected }) {
  const problems = [];
  const isOwn = r => r.path === CALLER || r.event === 'workflow_run';
  const ownSuites = new Set(runs.filter(isOwn).map(r => r.check_suite_id));
  const latestRuns = latestBy(runs.filter(r => !isOwn(r)), r => String(r.workflow_id) + ':' + r.event);
  const activeSuites = new Set(latestRuns.map(r => r.check_suite_id));
  const knownSuites = new Set(runs.map(r => r.check_suite_id));

  for (const run of latestRuns) {
    if (run.status !== 'completed' || !['success', 'skipped', 'neutral'].includes(run.conclusion)) {
      problems.push('workflow ' + run.name + ': ' + (run.status === 'completed' ? run.conclusion : run.status));
    }
  }
  for (const name of expected) {
    if (!latestRuns.some(run => run.name === name && run.event === 'pull_request' &&
        run.status === 'completed' && run.conclusion === 'success')) {
      problems.push('expected workflow ' + name + ': no successful pull request run');
    }
  }
  const current = checks.filter(c => {
    const suite = c.check_suite?.id;
    return !ownSuites.has(suite) && (!knownSuites.has(suite) || activeSuites.has(suite));
  });
  const latestChecks = latestBy(current, c => [c.app?.id || '', c.check_suite?.id || '', c.name].join(':'));
  for (const c of latestChecks) {
    if (c.status !== 'completed' || !['success', 'skipped', 'neutral'].includes(c.conclusion)) {
      problems.push('check ' + c.name + ': ' + (c.status === 'completed' ? c.conclusion : c.status));
    }
  }
  const latestStatuses = latestBy(statuses, s => s.context).filter(s => s.context !== AUTO);
  for (const s of latestStatuses) if (s.state !== 'success') problems.push('status ' + s.context + ': ' + s.state);

  for (const req of required) {
    const anyApp = !req.app || req.app === -1;
    const pass = latestChecks.some(c => c.name === req.context && (anyApp || c.app?.id === req.app) &&
      c.status === 'completed' && c.conclusion === 'success') ||
      (anyApp && latestStatuses.some(s => s.context === req.context && s.state === 'success'));
    if (!pass) problems.push('required check ' + req.context + ': not successful');
  }
  if (!latestChecks.some(c => c.status === 'completed' && c.conclusion === 'success')) {
    problems.push('No successful CI check exists.');
  }
  return [...new Set(problems)];
}

async function main() {
  const fs = require('fs');
  const event = JSON.parse(fs.readFileSync(process.env.GITHUB_EVENT_PATH, 'utf8'));
  const repo = process.env.GITHUB_REPOSITORY;
  const owner = repo.split('/')[0];
  const apiBase = process.env.GITHUB_API_URL || 'https://api.github.com';
  const token = process.env.GH_TOKEN;
  const eventName = process.env.GITHUB_EVENT_NAME;
  const defaultBranch = event.repository.default_branch;
  const dryRun = process.env.DRY_RUN === 'true';
  const enc = encodeURIComponent;
  const r = (p = '') => 'repos/' + repo + p;

  async function req(path, method = 'GET', body) {
    if (dryRun && method !== 'GET') {
      console.log('Dry run:', method, path, JSON.stringify(body || {}));
      return {};
    }
    const res = await fetch(apiBase + '/' + path.replace(/^\//, ''), {
      method,
      headers: {
        Authorization: 'Bearer ' + token,
        Accept: 'application/vnd.github+json',
        'X-GitHub-Api-Version': '2022-11-28',
        ...(body ? { 'Content-Type': 'application/json' } : {})
      },
      body: body ? JSON.stringify(body) : undefined
    });
    const text = await res.text();
    let data;
    try { data = text ? JSON.parse(text) : null; } catch { data = text; }
    if (!res.ok) {
      const e = new Error(method + ' ' + path + ': ' + res.status + ' ' + (typeof data === 'string' ? data : data?.message));
      e.status = res.status;
      throw e;
    }
    return data;
  }
  async function pages(path, key) {
    const out = [];
    for (let page = 1; page <= 20; page++) {
      const data = await req(path + (path.includes('?') ? '&' : '?') + 'per_page=100&page=' + page);
      const list = key ? data[key] : data;
      if (!Array.isArray(list)) throw new Error('Unexpected response from ' + path);
      out.push(...list);
      if (list.length < 100) return out;
    }
    throw new Error('Too many pages from ' + path);
  }

  const holds = ['needs-card', 'do-not-merge', 'do not merge', 'hold', 'on-hold', 'blocked', 'wip'];
  const labelsOf = pr => (pr.labels || []).map(l => String(typeof l === 'string' ? l : l.name).toLowerCase());

  async function processPr(number, expectedSha) {
    let pr = await req(r('/pulls/' + number));
    if (pr.state !== 'open' || pr.user?.login !== 'dependabot[bot]' ||
        pr.head.repo?.full_name !== repo || pr.base.ref !== defaultBranch ||
        !pr.head.ref.startsWith('dependabot/')) {
      console.log('#' + number + ': skipped; not an open Dependabot PR targeting the default branch.');
      return;
    }
    const sha = pr.head.sha;
    if (expectedSha && sha !== expectedSha) {
      console.log('#' + number + ': skipped; the head changed.');
      return;
    }
    const commits = await pages(r('/pulls/' + number + '/commits'));
    if (!verifiedCommits(commits, pr)) {
      console.log('#' + number + ': left open; commits are not exclusively verified Dependabot commits.');
      return;
    }
    const fetched = eventName === 'pull_request_target'
      ? JSON.parse(process.env.DEPENDABOT_METADATA || '[]') : null;
    const deps = combine(fetched, commits);
    const ecosystem = ECOSYSTEMS[pr.head.ref.split('/')[1]];
    const policy = await classify(deps, async d => {
      if (!ecosystem) return false;
      try {
        const affects = d.dependencyName + '@' + d.prevVersion.replace(/^v/, '');
        const advisories = await req('advisories?ecosystem=' + enc(ecosystem) + '&affects=' + enc(affects) + '&per_page=100');
        const next = parseVersion(d.newVersion);
        return advisories.some(a => !a.withdrawn_at && (a.vulnerabilities || []).some(v => {
          const fixed = parseVersion(v.first_patched_version);
          return v.package?.name?.toLowerCase() === d.dependencyName.toLowerCase() &&
            fixed && next && compare(next, fixed) >= 0;
        }));
      } catch (e) {
        console.log('#' + number + ': advisory lookup failed. ' + e.message);
        return false;
      }
    });
    console.log('#' + number + ': ' + policy.decision + '. ' + policy.reason);

    if (policy.decision === 'major') {
      try {
        await req(r('/labels/needs-card'));
      } catch (e) {
        if (e.status !== 404) throw e;
        await req(r('/labels'), 'POST', {
          name: 'needs-card', color: 'd4c5f9',
          description: 'Major dependency update for the family chief to track as a card'
        });
      }
      if (!labelsOf(pr).includes('needs-card')) {
        await req(r('/issues/' + number + '/labels'), 'POST', { labels: ['needs-card'] });
      }
      if (pr.auto_merge && !dryRun) {
        const result = await req('graphql', 'POST', {
          query: 'mutation($id:ID!){disablePullRequestAutoMerge(input:{pullRequestId:$id}){pullRequest{number}}}',
          variables: { id: pr.node_id }
        });
        if (result.errors) throw new Error('Could not disable existing auto-merge.');
      }
      return;
    }
    if (policy.decision !== 'eligible') return;

    // Record the classification made with dependabot/fetch-metadata for this exact head.
    let statuses = await pages(r('/commits/' + sha + '/statuses'));
    if (eventName === 'pull_request_target') {
      await req(r('/statuses/' + sha), 'POST', {
        state: 'success', context: AUTO, description: 'eligible:pull/' + number
      });
    } else if (eventName !== 'workflow_dispatch') {
      const recorded = latestBy(statuses, s => s.context).find(s => s.context === AUTO);
      if (recorded && (recorded.state !== 'success' ||
          recorded.creator?.login !== 'github-actions[bot]' ||
          recorded.description !== 'eligible:pull/' + number)) {
        console.log('#' + number + ': left open; recorded classification is not trusted.');
        return;
      }
      // PRs opened before rollout have no recorded status; their signed commits were classified above.
    }

    if (pr.draft || labelsOf(pr).some(l => holds.includes(l))) {
      console.log('#' + number + ': left open; draft or hold label.');
      return;
    }
    const reviews = await pages(r('/pulls/' + number + '/reviews'));
    const reviewByUser = new Map();
    for (const review of reviews) {
      if (['APPROVED', 'CHANGES_REQUESTED', 'DISMISSED'].includes(review.state)) {
        reviewByUser.set(review.user?.login, review.state);
      }
    }
    if ([...reviewByUser.values()].includes('CHANGES_REQUESTED')) {
      console.log('#' + number + ': left open; a reviewer requested changes.');
      return;
    }

    const encodedBase = defaultBranch.split('/').map(enc).join('/');
    const branch = await req(r('/branches/' + encodedBase));
    // This endpoint is not paginated.
    const rules = await req(r('/rules/branches/' + encodedBase));
    if (!Array.isArray(rules)) throw new Error('Could not read branch rules.');
    const required = JSON.parse(process.env.REQUIRED_CHECKS || '[]').map(context => ({ context, app: null }));
    let strict = Boolean(JSON.parse(process.env.STRICT_BRANCH || 'false'));
    const protection = branch.protection?.required_status_checks;
    if (branch.protection?.enabled && protection) {
      for (const c of protection.checks || []) required.push({ context: c.context, app: c.app_id ?? null });
      for (const context of protection.contexts || []) required.push({ context, app: null });
    }
    for (const rule of rules) {
      if (rule.type === 'required_status_checks') {
        strict = strict || Boolean(rule.parameters?.strict_required_status_checks_policy);
        for (const c of rule.parameters?.required_status_checks || []) {
          required.push({ context: c.context, app: c.integration_id ?? null });
        }
      }
    }

    const runs = await pages(r('/actions/runs?head_sha=' + sha), 'workflow_runs');
    const checks = await pages(r('/commits/' + sha + '/check-runs?filter=latest'), 'check_runs');
    statuses = await pages(r('/commits/' + sha + '/statuses'));
    const expected = JSON.parse(process.env.EXPECTED_WORKFLOWS || '[]');
    const problems = evaluateChecks({ runs, checks, statuses, required, expected });
    if (problems.length) {
      console.log('#' + number + ': left open; checks are not all green.\n' + problems.map(p => '- ' + p).join('\n'));
      return;
    }
    if (strict) {
      const cmp = await req(r('/compare/' + encodedBase + '...' + sha));
      if (cmp.behind_by > 0) {
        console.log('#' + number + ': left open; branch must be updated with the default branch.');
        return;
      }
    }
    for (let i = 0; i < 6; i++) {
      pr = await req(r('/pulls/' + number));
      if (pr.mergeable_state !== 'unknown') break;
      await new Promise(resolve => setTimeout(resolve, 2000));
    }
    if (pr.state !== 'open' || pr.draft || pr.head.sha !== sha || pr.base.ref !== defaultBranch ||
        labelsOf(pr).some(l => holds.includes(l))) {
      console.log('#' + number + ': left open; pull request changed during evaluation.');
      return;
    }
    if (pr.mergeable !== true || !['clean', 'has_hooks'].includes(pr.mergeable_state)) {
      console.log('#' + number + ': left open; GitHub merge state is ' + pr.mergeable_state + '.');
      return;
    }
    const repository = await req(r());
    if (repository.private || !repository.allow_squash_merge) {
      console.log('#' + number + ': left open; repository is private or squash merging is disabled.');
      return;
    }
    try {
      const merged = await req(r('/pulls/' + number + '/merge'), 'PUT', { merge_method: 'squash', sha });
      console.log('#' + number + ': ' + (dryRun ? 'would squash-merge' : merged.merged ? 'squash-merged' : 'not merged') + '.');
    } catch (e) {
      if ([403, 405, 409, 422].includes(e.status)) {
        console.log('::warning::#' + number + ' remains open because GitHub refused the merge: ' + e.message);
        return;
      }
      throw e;
    }
  }

  if (event.repository.private) {
    console.log('Skipped: repository is private.');
    return;
  }
  if (eventName === 'pull_request_target') {
    await processPr(event.pull_request.number, event.pull_request.head.sha);
  } else if (eventName === 'workflow_run') {
    const wr = event.workflow_run;
    const pulls = await pages(r('/pulls?state=open&base=' + enc(defaultBranch) + '&head=' + enc(owner + ':' + wr.head_branch)));
    for (const p of pulls) if (p.head.sha === wr.head_sha) await processPr(p.number, wr.head_sha);
  } else if (eventName === 'workflow_dispatch') {
    const pulls = await pages(r('/pulls?state=open&base=' + enc(defaultBranch)));
    for (const p of pulls) if (p.user?.login === 'dependabot[bot]') await processPr(p.number, p.head.sha);
  } else {
    throw new Error('Unsupported event: ' + eventName);
  }
}

module.exports = { commitMetadata, verifiedCommits, combine, classify, evaluateChecks };
if (require.main === module) {
  main().catch(e => { console.error(e.message); process.exitCode = 1; });
}
