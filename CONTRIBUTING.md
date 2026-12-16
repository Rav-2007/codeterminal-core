# Contributing to Mochiii

Thank you for helping. Mochiii is open source under the
[Apache License 2.0](LICENSE), and anyone may send a change. This page covers
how to send one, the rules every change to `main` must pass, the licence your
contribution is made under, and the sign-off each commit needs.

For how the code is laid out and how to work on it, start with
[`docs/HANDOFF.md`](docs/HANDOFF.md).

## How to send a change

1. **Talk first about anything bigger than a small fix.** Open an issue that
   says what you want to change and why, and wait for a maintainer to answer
   before you write a lot of code. A pull request that nobody asked for may be
   closed, however good it is.
2. **Fork the repository and branch from `main`.** One topic per pull request.
   Two unrelated fixes go in two pull requests.
3. **Run `make check` before you push.** It is the same gate suite CI runs.
   `make hooks` installs a pre-push hook that runs it for you.
4. **Add or change tests with the code.** A change in behaviour comes with a
   test that fails without it. A bug fix comes with a test that reproduces the
   bug.
5. **Sign off every commit** (see below).
6. **Open the pull request against `main`** and fill in the template. Say what
   changed, why, and how you tested it.

The first time you contribute, a maintainer must approve before CI runs on
your pull request. This is a GitHub rule for pull requests from forks.

## The rules for `main`

`main` is what users install, so nobody pushes to it directly, maintainers
included. Every change goes through a pull request, and GitHub refuses the
merge until all of these hold:

- **At least one approving review from a code owner.** The owners are listed
  in [`.github/CODEOWNERS`](.github/CODEOWNERS). The author of a pull request
  cannot approve it.
- **A fresh approval after every new push.** Pushing new commits after an
  approval cancels it, and a maintainer reviews again.
- **Every review conversation resolved.**
- **The required checks are green**, `offline gates` among them.
- **No force-push to `main` and no deleting it.**

On top of what GitHub enforces, maintainers keep to these rules:

- **A pull request is merged only when every CI job is green**, the build and
  test matrix included, not only the required checks.
- **Changes to `.github/`** (workflows, CODEOWNERS, these templates),
  **`scripts/`**, the `Makefile` and `.githooks/` change what the gates check,
  so they get the closest review. A change that weakens a gate must say so,
  and say why, in its description.
- **No secrets, keys or `.env` files** in a commit, a test fixture or a log.
  If you pushed one by mistake, say so at once. Removing it from the branch is
  not enough: the key must be revoked.
- **Security problems are reported privately**, never in a public issue or
  pull request. See [`.github/SECURITY.md`](.github/SECURITY.md).

## Your contribution is licensed under Apache-2.0

By submitting a contribution, you agree that it is licensed under the
[Apache License, Version 2.0](LICENSE), as section 5 of the licence describes.
There is no separate contributor licence agreement. The sign-off below is the
only other thing you are asked for.

Third-party code keeps its own licence. If your change adds a dependency, or
copies code from another project, add its licence text to
[`THIRD_PARTY_LICENSES.txt`](THIRD_PARTY_LICENSES.txt) and say so in the pull
request. Its licence must allow it to be distributed with Apache-2.0 code.

## Sign off every commit (DCO 1.1)

Each commit must end with a `Signed-off-by:` line that carries your name and
the same email as the commit's author:

```
Signed-off-by: Your Name <you@example.com>
```

By adding that line, you certify the Developer Certificate of Origin 1.1, which
is reproduced in full below. `git commit -s` adds the line for you. To sign off
commits already on your branch, run `git rebase --signoff main` and then
force-push the branch.

A sign-off is a statement you make yourself. Nobody can add one on your behalf.

[`scripts/dco.sh`](scripts/dco.sh) checks the commits a pull request adds, and
[`.github/workflows/dco.yml`](.github/workflows/dco.yml) runs it on every pull
request to `main`. For now it reports an unsigned commit but does not block the
merge. When it becomes a required check, a pull request with an unsigned commit
cannot be merged.

### Developer Certificate of Origin

The text below is reproduced verbatim from <https://developercertificate.org/>.

```
Developer Certificate of Origin
Version 1.1

Copyright (C) 2004, 2006 The Linux Foundation and its contributors.

Everyone is permitted to copy and distribute verbatim copies of this
license document, but changing it is not allowed.


Developer's Certificate of Origin 1.1

By making a contribution to this project, I certify that:

(a) The contribution was created in whole or in part by me and I
    have the right to submit it under the open source license
    indicated in the file; or

(b) The contribution is based upon previous work that, to the best
    of my knowledge, is covered under an appropriate open source
    license and I have the right under that license to submit that
    work with modifications, whether created in whole or in part
    by me, under the same open source license (unless I am
    permitted to submit under a different license), as indicated
    in the file; or

(c) The contribution was provided directly to me by some other
    person who certified (a), (b) or (c) and I have not modified
    it.

(d) I understand and agree that this project and the contribution
    are public and that a record of the contribution (including all
    personal information I submit with it, including my sign-off) is
    maintained indefinitely and may be redistributed consistent with
    this project or the open source license(s) involved.
```
