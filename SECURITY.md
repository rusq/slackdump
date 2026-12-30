# Security Policy

## Reporting a vulnerability

Please [report vulnerabilities privately on GitHub](https://github.com/rusq/slackdump/security/advisories/new).
Keep vulnerability details out of public issues and pull requests. Use
synthetic data and remove credentials and private workspace content from
any examples or logs.

We aim to acknowledge reports within seven days and will coordinate a fix
and disclosure timeline with the reporter.

## What to include

- The Slackdump version, platform, and command or feature affected.
- The steps that lead to the issue. Explain what an attacker controls,
  what the user must do, and any permissions or settings required.
- What you observed, what you expected, and how the difference could
  affect the user or their data. Identify any assumptions you haven't tested.
- Safe reproduction steps or a minimal test case, where practical.

For example, if a finding involves an untrusted archive, explain how a user
might obtain it, which command would process it, and who could access any
resulting output.

If testing could put people or data at risk, please report what you know
without attempting to demonstrate the full impact. Suggested fixes and
regression tests are welcome but optional.

## AI-assisted reports

We welcome AI-assisted research. Please review the findings yourself and
check the key claims against Slackdump's code or behavior before submitting.
Tell us how you verified them and where your verification stopped. If you
tested a function in isolation, explain how you believe the affected feature
reaches it and which parts of that workflow remain unverified.

## Alternative reporting method

You can also encrypt your report with the developer's PGP key, then attach
only the encrypted file to a GitHub issue with a generic title and description.

```console
slackdump tools encrypt -a report.md report.md.asc
```

This command encrypts the report for the developer; only the developer can
decrypt it. The developer key fingerprint is:

```text
3375 30DD 887F B454 C4FC  6E7F 23B9 DBD7 FAE5 4FCD
```
