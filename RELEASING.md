# Releasing

Artifacts: the Go module `github.com/dimipaun/pgcut` (released by the tag itself), the npm package
`pgcut`, staged on npm by the same tag, and
`io.github.dimipaun:pgcut-runtime`, staged on Maven Central by the Vanniktech Maven Publish
plugin when a `v*` tag is pushed. The setup is the one [besh](https://github.com/dimipaun/besh)
already releases with (same Central account, namespace and signing key). Every step below is
run by the owner; no agent touches the portal, the GPG key, the secrets or the tag.

## Owner steps (once)

1. Create a GitHub Environment named `release` (Settings > Environments) with a deployment tag
   rule `v*` and yourself as required reviewer.
2. Add the same four environment secrets besh's `release` environment has:
   `MAVEN_CENTRAL_USERNAME`, `MAVEN_CENTRAL_PASSWORD` (a Central portal user token; generate a new
   one at https://central.sonatype.com/usertoken if the old one is not at hand),
   `SIGNING_IN_MEMORY_KEY` (`gpg --export-secret-keys --armor <KEYID>` of besh's key) and
   `SIGNING_IN_MEMORY_KEY_PASSWORD`. GitHub cannot copy secrets between repositories.

3. npm, once, shortly before the first release that includes it. The account needs 2FA.
   - Claim the name: in `node/`, `npm login`, `npm ci`, `npm run build`, `npm publish`. This publishes `0.0.0`.
   - In the package's settings on npmjs.com, add a [trusted publisher](https://docs.npmjs.com/trusted-publishers):
     GitHub Actions, `dimipaun`, `pgcut`, workflow `release.yml`, environment `release`, and only
     `npm stage publish` allowed. npm drops the configuration if nothing is published through it within 2 days.

   Until then the `npm` job of a release fails; the other jobs do not depend on it.

## Each release

`git tag v0.1.0 && git push origin v0.1.0`, on a commit already in `main` (the workflow refuses
anything else). Approve the `release` environment. The `publish` job builds, sets the version
from the tag and runs `publishToMavenCentral`, which uploads a signed bundle without releasing it;
the `release` job builds the CLI binaries (linux and darwin, amd64 and arm64, with `SHA256SUMS`) and
creates the GitHub release with them.

Then open Deployments at https://central.sonatype.com, wait for validation, check it holds
`pgcut-runtime` at the right version, signed, and click Publish. If something is wrong, drop the
deployment and delete the GitHub release and tag (`gh release delete vX.Y.Z --cleanup-tag`).

For npm, approve the version under Staged Packages on npmjs.com, or with `npm stage approve <stage-id>`; it asks
for 2FA. Reject it there if something is wrong: a published version cannot be replaced.

Local build: `./gradlew publishToMavenLocal` (in `java/`) works with no key; a non-SNAPSHOT
`VERSION_NAME` without a key fails the build.
