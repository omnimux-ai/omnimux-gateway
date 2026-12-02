# Security Policy

> [!IMPORTANT]
> **Bulk Reporting Policy:** If you need to submit multiple vulnerability reports in bulk, please open a single consolidated [GitHub Private Security Advisory](https://github.com/omnimux-ai/omnimux-gateway/security/advisories/new) first to coordinate review. Uncoordinated bulk submissions may be closed without review.

## Supported Versions

We provide security updates for the following versions:

| Version | Supported |
| --- | --- |
| Latest (`main` / latest release) | :white_check_mark: |
| Older | :x: |

We strongly recommend running the latest release or `main` build for security fixes.

## Reporting a Vulnerability

**Do NOT** report security vulnerabilities in public GitHub Issues.

### How to Report

Please use GitHub Security Advisories to "[Open a draft security advisory](https://github.com/omnimux-ai/omnimux-gateway/security/advisories/new)" in `omnimux-ai/omnimux-gateway`. This provides a private communication channel for coordinating triage and fixes.

If a vulnerability originates solely in upstream [QuantumNous/new-api](https://github.com/QuantumNous/new-api), please mention that in the advisory so coordination with upstream can be arranged where appropriate.

### What to Include

To help us investigate and resolve the issue quickly, please include:

1. **Vulnerability Type** - Brief description (e.g., XSS, CSRF, auth bypass, secret leak, billing/quota bypass)
2. **Affected Component** - File paths, CLI commands, endpoints, or modules
3. **Reproduction Steps** - Minimal, redacted steps to reproduce
4. **Impact Assessment** - Severity and potential blast radius
5. **Proof of Concept** - Redacted PoC or logs (never test against production or third-party instances)
6. **Suggested Fix** - Optional patch or mitigation ideas

## Response Process

1. **Acknowledgment:** We aim to acknowledge receipt of your report within **48 hours**.
2. **Initial Assessment:** We will review reproduction and scope and communicate next steps within **7 days**.
3. **Fix Development:** Fixes are prioritized by severity and verified with regression tests.
4. **Security Advisory:** After a fix ships, we may publish a GitHub Security Advisory with credit if requested.

## Security Best Practices

When deploying and using OmniMux Gateway (and `@omnimux/cli`), follow these practices:

### Deployment Security

- **Use HTTPS:** Serve the web console and APIs over HTTPS and set `SESSION_COOKIE_SECURE=true` with exact `SESSION_COOKIE_TRUSTED_URL` origins
- **Network & Proxy Isolation:** Set `TRUSTED_PROXIES` explicitly (`none` or your reverse proxy CIDRs) and avoid exposing databases or Redis to the public internet
- **Regular Updates:** Stay on current releases and review migration notes before upgrading

### API Key & CLI Security

- **Least Privilege & Isolation:** Scope API keys by group/quota and avoid printing raw `sk-` keys into logs or agent transcripts (`omnimux tokens apply` / `tokens exec` avoid exposing keys to stdout)
- **Local Secrets Permissions:** Keep `~/.config/omnimux/secrets.json` restricted (`0600`) and rotate compromised credentials promptly

### Required Security Configuration

- `SESSION_SECRET` - Persistent random secret (shared across all nodes)
- `SQL_DSN` - Encrypted/authenticated database DSN
- `REDIS_CONN_STRING` - Authenticated Redis connection string
- `SESSION_COOKIE_SECURE` and `SESSION_COOKIE_TRUSTED_URL` - Required for HTTPS cookie/origin enforcement

## Disclaimer

This project is provided "as is" without any express or implied warranty under AGPL-3.0. Users are responsible for securing their own deployments.
