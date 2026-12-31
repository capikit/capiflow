# Security

## Reporting a problem

Please do not open a public issue. Use [Report a vulnerability](https://github.com/capikit/capiflow/security/advisories/new): only the maintainer sees it.

Tell us the version (`capiflow version`), what happens and how to repeat it. Use made-up data, never real passwords or keys.

capiflow is maintained by one person, so there is no fixed deadline. Security problems come before other work, and you are credited in the release notes if you want to be.

## Versions that get fixes

Only the latest release. Until 1.0 there are no fixes for older versions: update with `capiflow admin update`.

## Checking a release

Releases are signed with a key kept outside GitHub. A server checks the signature by itself before it installs an update, and so does the installer (`deploy/install.sh`).

To check a download by hand, use [minisign](https://jedisct1.github.io/minisign/) in the folder with the release's files:

```sh
minisign -Vm SHA256SUMS -P RWQX4dS0hN1LnnBen2VJ0lLEZoCegZ63vuY0mEg6mIIQLVbHqrQr0wN8
sha256sum --check --ignore-missing SHA256SUMS
```

The first command must show `capiflow` and the version you downloaded: the same key signs other versions, and other programs.

How capiflow protects a server is in [Keep it safe](docs/guide/safety.md).
