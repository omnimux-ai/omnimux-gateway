import { describe, it } from 'node:test'
import assert from 'node:assert/strict'

import {
  EXPECTED_PACKAGE_NAME,
  EXPECTED_RELEASE_ASSETS,
  EXPECTED_REPO_URL,
  classifyCliCommits,
  compareCliVersions,
  decideNpmPublish,
  hasChangelogSection,
  isNpmNotFoundError,
  isUserFacingCliPath,
  parseCliArgs,
  parseCliVersion,
  summarizeReleaseStatus,
  validatePackageMetadata,
  validateReleaseSourcePolicy,
} from './cli-release-guard.mjs'

describe('parseCliVersion and compareCliVersions', () => {
  it('parses valid stable and beta versions with or without cli-v prefix', () => {
    const cases = [
      {
        input: '0.5.3',
        expected: {
          version: '0.5.3',
          tag: 'cli-v0.5.3',
          channel: 'stable',
          npmDistTag: 'latest',
          isPrerelease: false,
          major: 0,
          minor: 5,
          patch: 3,
          beta: null,
        },
      },
      {
        input: 'cli-v0.5.4',
        expected: {
          version: '0.5.4',
          tag: 'cli-v0.5.4',
          channel: 'stable',
          npmDistTag: 'latest',
          isPrerelease: false,
          major: 0,
          minor: 5,
          patch: 4,
          beta: null,
        },
      },
      {
        input: 'cli-v0.6.0-beta.2',
        expected: {
          version: '0.6.0-beta.2',
          tag: 'cli-v0.6.0-beta.2',
          channel: 'beta',
          npmDistTag: 'beta',
          isPrerelease: true,
          major: 0,
          minor: 6,
          patch: 0,
          beta: 2,
        },
      },
    ]

    for (const tc of cases) {
      const got = parseCliVersion(tc.input)
      assert.ok(got, `expected ${tc.input} to parse`)
      for (const [k, v] of Object.entries(tc.expected)) {
        assert.equal(got[k], v, `${tc.input}.${k}`)
      }
    }
  })

  it('rejects malformed or unsupported prerelease versions', () => {
    for (const bad of ['', 'v0.5.3', '0.5', '0.05.3', '0.5.3-alpha.1', '0.5.3-beta.01', null]) {
      assert.equal(parseCliVersion(bad), null, `expected reject for ${String(bad)}`)
    }
  })

  it('orders semver and puts stable ahead of beta for same base version', () => {
    const pairs = [
      ['0.5.3', '0.5.4', -1],
      ['0.5.10', '0.5.3', 1],
      ['0.6.0-beta.1', '0.6.0-beta.2', -1],
      ['0.6.0-beta.9', '0.6.0', -1],
      ['0.6.0', '0.6.0-beta.9', 1],
      ['cli-v0.5.3', '0.5.3', 0],
    ]
    for (const [a, b, expected] of pairs) {
      assert.equal(compareCliVersions(a, b), expected, `${a} vs ${b}`)
    }
  })
})

describe('hasChangelogSection', () => {
  const sampleChangelog = [
    '# Changelog',
    '',
    '## 0.5.30',
    '',
    '- Future release entry',
    '',
    '## 0.5.4',
    '',
    '### Fixed',
    '',
    '## 0.5.3',
    '',
    '### Fixed',
    '',
    '- Keep repository metadata in cli/package.json.',
    '',
    '## 0.5.2',
    '',
  ].join('\n')

  it('matches exact non-empty version sections without prefix collisions', () => {
    assert.equal(hasChangelogSection(sampleChangelog, '0.5.3'), true)
    assert.equal(hasChangelogSection(sampleChangelog, 'cli-v0.5.3'), true)
    assert.equal(hasChangelogSection(sampleChangelog, '0.5.30'), true)
    assert.equal(hasChangelogSection('## 0.5.30\n\n- Something', '0.5.3'), false)
    assert.equal(hasChangelogSection('## [0.5.3] - 2026-12-01\n- Added guard', '0.5.3'), true)
  })

  it('rejects empty, subheading-only, or missing sections', () => {
    assert.equal(hasChangelogSection(sampleChangelog, '0.5.4'), false)
    assert.equal(hasChangelogSection(sampleChangelog, '0.5.2'), false)
    assert.equal(hasChangelogSection(sampleChangelog, '0.5.9'), false)
  })
})

describe('validatePackageMetadata', () => {
  const validPkg = {
    name: EXPECTED_PACKAGE_NAME,
    version: '0.5.3',
    repository: {
      type: 'git',
      url: EXPECTED_REPO_URL,
      directory: 'cli',
    },
    publishConfig: {
      access: 'public',
    },
  }

  it('accepts exact OIDC provenance metadata and version parity', () => {
    const res = validatePackageMetadata(validPkg, '0.5.3')
    assert.equal(res.ok, true)
    assert.deepEqual(res.errors, [])
  })

  it('rejects version drift, uppercase repository URL, missing directory, or private access', () => {
    const cases = [
      { ...validPkg, version: '0.5.2' },
      { ...validPkg, name: 'omnimux-cli' },
      { ...validPkg, repository: { type: 'git', url: EXPECTED_REPO_URL.toUpperCase(), directory: 'cli' } },
      { ...validPkg, repository: { type: 'git', url: EXPECTED_REPO_URL } },
      { ...validPkg, private: true },
      { ...validPkg, publishConfig: { access: 'restricted' } },
    ]
    for (const pkg of cases) {
      const res = validatePackageMetadata(pkg, '0.5.3')
      assert.equal(res.ok, false)
      assert.ok(res.errors.length >= 1)
    }
  })
})

describe('validateReleaseSourcePolicy', () => {
  it('enforces origin/main ancestry for stable releases and warns on beta', () => {
    const stableOffMain = validateReleaseSourcePolicy({
      channel: 'stable',
      isMainAncestor: false,
      existingRelease: null,
      eventName: 'push',
    })
    assert.equal(stableOffMain.ok, false)

    const betaOnMain = validateReleaseSourcePolicy({
      channel: 'beta',
      isMainAncestor: true,
      existingRelease: null,
      eventName: 'push',
    })
    assert.equal(betaOnMain.ok, true)
    assert.equal(betaOnMain.warnings.length, 1)
  })

  it('blocks tag-push overwrite of a public Release but allows draft/manual recovery', () => {
    const pushConflict = validateReleaseSourcePolicy({
      channel: 'stable',
      isMainAncestor: true,
      existingRelease: { exists: true, isDraft: false, tagName: 'cli-v0.5.3' },
      eventName: 'push',
    })
    assert.equal(pushConflict.ok, false)

    const manualRecovery = validateReleaseSourcePolicy({
      channel: 'stable',
      isMainAncestor: true,
      existingRelease: { exists: true, isDraft: false, tagName: 'cli-v0.5.3' },
      eventName: 'workflow_dispatch',
      dryRun: false,
    })
    assert.equal(manualRecovery.ok, true)
    assert.equal(manualRecovery.warnings.length, 1)

    const draftResume = validateReleaseSourcePolicy({
      channel: 'stable',
      isMainAncestor: true,
      existingRelease: { exists: true, isDraft: true, tagName: 'cli-v0.5.3' },
      eventName: 'push',
    })
    assert.equal(draftResume.ok, true)
  })
})

describe('decideNpmPublish and isNpmNotFoundError', () => {
  it('detects npm 404 errors across CLI messages', () => {
    assert.equal(isNpmNotFoundError('npm error code E404\nnpm error 404 No match found for version 9.9.9'), true)
    assert.equal(isNpmNotFoundError('npm error code ENEEDAUTH'), false)
  })

  it('handles publish, advance-tag, verify, and reject transitions', () => {
    const table = [
      {
        name: 'fresh publish with prior version on latest',
        input: { version: '0.5.4', versionExists: false, integrityMatches: false, channelVersion: '0.5.3' },
        want: { action: 'publish', ok: true },
      },
      {
        name: 'first package publish when channel tag is empty',
        input: { version: '0.5.4', versionExists: false, integrityMatches: false, channelVersion: null },
        want: { action: 'publish', ok: true },
      },
      {
        name: 'beta publish while stable latest exists is tracked independently',
        input: { version: '0.6.0-beta.1', versionExists: false, integrityMatches: false, channelVersion: null },
        want: { action: 'publish', ok: true },
      },
      {
        name: 'tarball uploaded earlier with matching integrity and stale tag',
        input: { version: '0.5.4', versionExists: true, integrityMatches: true, channelVersion: '0.5.3' },
        want: { action: 'advance-tag', ok: true },
      },
      {
        name: 'idempotent re-verify when already live and channel matches',
        input: { version: '0.5.3', versionExists: true, integrityMatches: true, channelVersion: '0.5.3' },
        want: { action: 'verify', ok: true },
      },
      {
        name: 'idempotent re-verify when channel already moved ahead',
        input: { version: '0.5.3', versionExists: true, integrityMatches: true, channelVersion: '0.5.4' },
        want: { action: 'verify', ok: true },
      },
      {
        name: 'rejects integrity mismatch to prevent artifact mutation',
        input: { version: '0.5.3', versionExists: true, integrityMatches: false, channelVersion: '0.5.3' },
        want: { action: 'reject', ok: false },
      },
      {
        name: 'rejects missing version when channel tag is already at or ahead of target',
        input: { version: '0.5.3', versionExists: false, integrityMatches: false, channelVersion: '0.5.4' },
        want: { action: 'reject', ok: false },
      },
    ]

    for (const tc of table) {
      const got = decideNpmPublish(tc.input)
      assert.equal(got.action, tc.want.action, tc.name)
      assert.equal(got.ok, tc.want.ok, tc.name)
    }
  })
})

describe('classifyCliCommits and summarizeReleaseStatus', () => {
  it('distinguishes user-facing paths from internal docs and tests', () => {
    assert.equal(isUserFacingCliPath('cli/src/commands/skill.js'), true)
    assert.equal(isUserFacingCliPath('cli/skill/omnimux/SKILL.md'), true)
    assert.equal(isUserFacingCliPath('cli/plugin/omnimux-mcp/SKILL.md'), true)
    assert.equal(isUserFacingCliPath('cli/scripts/install.sh'), true)
    assert.equal(isUserFacingCliPath('cli/docs/schema.md'), true)
    assert.equal(isUserFacingCliPath('cli/package.json'), true)

    assert.equal(isUserFacingCliPath('cli/AGENTS.md'), false)
    assert.equal(isUserFacingCliPath('cli/README.md'), false)
    assert.equal(isUserFacingCliPath('cli/CHANGELOG.md'), false)
    assert.equal(isUserFacingCliPath('cli/test/skill-layout.test.js'), false)

    const summary = classifyCliCommits([
      { sha: 'aaaa1111', subject: 'docs: tighten cli AGENTS.md', files: ['cli/AGENTS.md'] },
      { sha: 'bbbb2222', subject: 'fix: handle timeout', files: ['cli/src/client.js', 'cli/test/client.test.js'] },
    ])
    assert.equal(summary.userFacingCommits.length, 1)
    assert.equal(summary.internalOnlyCommits.length, 1)
    assert.deepEqual(summary.userFacingCommits[0].userFacingFiles, ['cli/src/client.js'])
  })

  it('reports up_to_date, docs_or_tests_only, release_recommended, and channel_skew', () => {
    const syncedGithub = {
      exists: true,
      isDraft: false,
      assetNames: [...EXPECTED_RELEASE_ASSETS],
    }
    const syncedNpm = { latest: '0.5.3' }

    assert.equal(
      summarizeReleaseStatus({
        latestTag: 'cli-v0.5.3',
        packageVersion: '0.5.3',
        commits: [],
        githubRelease: syncedGithub,
        npmInfo: syncedNpm,
      }).status,
      'up_to_date',
    )

    assert.equal(
      summarizeReleaseStatus({
        latestTag: 'cli-v0.5.3',
        packageVersion: '0.5.3',
        commits: [{ sha: '1111', subject: 'docs: cli guide', files: ['cli/AGENTS.md', 'cli/test/foo.test.js'] }],
        githubRelease: syncedGithub,
        npmInfo: syncedNpm,
      }).status,
      'docs_or_tests_only',
    )

    assert.equal(
      summarizeReleaseStatus({
        latestTag: 'cli-v0.5.3',
        packageVersion: '0.5.3',
        commits: [{ sha: '2222', subject: 'feat: new command', files: ['cli/src/bin.js'] }],
        githubRelease: syncedGithub,
        npmInfo: syncedNpm,
      }).status,
      'release_recommended',
    )

    const skewed = summarizeReleaseStatus({
      latestTag: 'cli-v0.5.3',
      packageVersion: '0.5.3',
      commits: [],
      githubRelease: { exists: true, isDraft: false, assetNames: ['SHA256SUMS'] },
      npmInfo: { latest: '0.5.2' },
    })
    assert.equal(skewed.status, 'channel_skew')
    assert.ok(skewed.channels.skewReasons.includes('missing_github_assets'))
    assert.ok(skewed.channels.skewReasons.includes('npm_version_mismatch'))
    assert.equal(skewed.channels.missingAssets.length, 6)

    const offlineStatus = summarizeReleaseStatus({
      latestTag: 'cli-v0.5.3',
      packageVersion: '0.5.3',
      commits: [{ sha: '2222', subject: 'feat: new command', files: ['cli/src/bin.js'] }],
      githubRelease: null,
      npmInfo: null,
      offline: true,
    })
    assert.equal(offlineStatus.status, 'release_recommended')

    const queryErrStatus = summarizeReleaseStatus({
      latestTag: 'cli-v0.5.3',
      packageVersion: '0.5.3',
      commits: [],
      githubRelease: { exists: false, error: 'gh rate limit', assetNames: [] },
      npmInfo: { latest: null, error: 'npm timeout' },
    })
    assert.equal(queryErrStatus.status, 'channel_skew')
    assert.ok(queryErrStatus.channels.skewReasons.includes('github_query_error'))
    assert.ok(queryErrStatus.channels.skewReasons.includes('npm_query_error'))

    const parsedFlags = parseCliArgs(['--json', 'status', '--offline'])
    assert.deepEqual(parsedFlags.positionals, ['status'])
    assert.equal(parsedFlags.flags.json, true)
    assert.equal(parsedFlags.flags.offline, true)
  })
})
