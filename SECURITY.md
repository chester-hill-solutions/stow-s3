# Security Policy

## Reporting a vulnerability

Report privately through GitHub's security advisory form:
**Security → Report a vulnerability** on
[`chester-hill-solutions/stow-s3`](https://github.com/chester-hill-solutions/stow-s3).

Please do not open a public issue for a suspected vulnerability. Include the
output of `stow-s3 --version`, the `doctor --json` report, and the steps that
reproduce it. There is no guaranteed response time; this is a small project with
one maintainer, and a report that arrives with a reproduction gets fixed faster
than one that does not.

## What this software is, and what it runs with

`stow-s3` is a local development and test service. It speaks the S3 wire
protocol, so existing SDK code works against it unchanged, and it stores objects
on the local filesystem. It is **not** production object storage.

The honest description of its blast radius, taken from the code rather than from
intent:

| Property | Where it comes from |
|---|---|
| It holds a serving process with the caller's filesystem and network privileges for as long as it runs | `stow-s3 serve` binds a listener and reads `AWS_*` / `STOW_*` from the environment |
| The S3 listener uses one credential pair. Clients share the permissions granted to that server. | [Request handling](blood/app/s3.blood) and [SigV4 validation](blood/app/s3_request.blood) |
| The default listener binds to loopback. Stow generates missing local credentials at startup. | [CLI options](blood/app/cli_options.blood) |
| Destructive admin routes require a token. Read-only admin routes allow trusted loopback requests without forwarding headers. | [Admin policy](blood/app/admin_cors.blood) |
| Prepared workspaces use the host filesystem and provide no syscall isolation. | [Workspace preparation](blood/app/workspace_backend.blood) |
| Preparation skips sensitive-looking paths by default, including SSH files and AWS credentials. | [Input handling](blood/app/workspace_seed.blood) and [path rules](blood/app/workspace_archive.blood) |

**The workspace is the one to be careful with.** Handing a prepared workspace to
an agent that reads untrusted text hands that agent a directory. Isolation
between workspaces is a naming discipline inside one filesystem, not an OS
boundary. Do not point a workspace at a directory whose contents you would not
want that agent able to read, and do not use it as a containment mechanism for
code you have not reviewed.

Writes that reach a real provider require explicit consent and are off by
default. A run-through server propagates nothing upstream unless both a policy
and `STOW_ALLOW_LIVE_WRITES` are set — see
[`docs/adr/0005-live-write-requires-explicit-consent.md`](docs/adr/0005-live-write-requires-explicit-consent.md).

## Supported versions

Security fixes land on the current minor line only. There is no long-term
support branch; `v0.1.0` and `v0.2.0` predate both of the product's pillars and
should not be deployed.
