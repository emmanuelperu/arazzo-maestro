# Governance

`arazzo-maestro` is a small project with a single lead maintainer and a
backup maintainer. This page says who decides, who does what, and how
the project goes on if the lead maintainer is not available.

## Roles

| Role | Who | Responsibilities |
|---|---|---|
| Lead maintainer | [emmanuelperu](https://github.com/emmanuelperu) | Direction and roadmap, issue triage, review and merge of pull requests, releases, vulnerability reports, repository settings, website and domain |
| Backup maintainer | [germainlefebvre4](https://github.com/germainlefebvre4) | Takes over issues, pull requests and releases when the lead maintainer is unavailable |
| Contributor | Anyone | Opens issues and pull requests, following [`CONTRIBUTING.md`](./CONTRIBUTING.md) |

## How decisions are made

- Changes are proposed and discussed in public, in GitHub issues and
  pull requests. Vulnerability reports are the exception: they stay
  private until a fix is published, see [`SECURITY.md`](./SECURITY.md).
- The lead maintainer has the final say, and explains in the issue or
  pull request why a proposal is declined.
- The rules in [`.agents/rules/`](./.agents/rules/) apply to everyone,
  maintainers included. Changing one takes a pull request.
- Planned work is listed in [`docs/ROADMAP.md`](./docs/ROADMAP.md).

## Continuity

If the lead maintainer cannot or no longer wants to maintain the
project, the backup maintainer takes over: when the lead maintainer
asks, or after 14 days without a response to a direct message, planned
absences aside. The takeover is announced in a GitHub issue.

Once the takeover is confirmed, the backup maintainer can handle issues,
accept changes and publish a release within a week.

The backup maintainer has write access to the repository, which covers:

- opening, triaging and closing issues;
- merging pull requests once the required checks pass;
- publishing a release by pushing a `vX.Y.Z` tag, as described in
  [`.agents/skills/releasing/SKILL.md`](./.agents/skills/releasing/SKILL.md).
  The release workflow builds, signs and publishes everything with
  short-lived GitHub credentials: no personal key or password is needed.

Private vulnerability reports are only visible to the lead maintainer,
who can add the backup maintainer to a report. If the lead maintainer is
unavailable, [`SECURITY.md`](./SECURITY.md#if-you-get-no-answer) explains
how to reach the backup maintainer.

Repository settings and the `arazzo-maestro.dev` domain stay with the
lead maintainer. If they become out of reach, the project can continue
in a fork under the [Apache License 2.0](./LICENSE), announced in this
repository.

## Changing roles

All maintainers have two-factor authentication enabled on their GitHub
account.

Regular contributors can be invited as maintainers by the lead
maintainer, with their agreement. Any change of role is made through a
pull request on this page.
