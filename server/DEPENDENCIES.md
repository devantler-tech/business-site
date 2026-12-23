# Dependency review

Reviewed on 15 October 2026 against the actual executable's compiled Go modules;
the SCS row was re-reviewed on 24 October 2026 for its upstream revision pin.
The CalDAV libraries and their recurrence dependency were reviewed on 27 November 2026
when the calendar observation worker first linked them into the executable.
The R2 client's AWS SDK modules were reviewed on 2 December 2026 when the
account removal journal was linked into the executable.
The SES client and credential provider use the same reviewed AWS SDK revision.
The STS, SES and credential modules, the SDK modules that moved with them, smithy-go
and go-webdav were re-reviewed on 22 December 2026 at the revisions of their releases;
the license texts are unchanged.
Packaging verifies this table against the executable before distributing it.
This is an engineering inventory, not Danish legal clearance or a new
license for Devantler Tech's application. The application remains governed by
its repository's own terms. No hosted service or paid enrollment is introduced.

| Compiled module                                               | Version                              | Upstream license                                                                                                                                |
|---------------------------------------------------------------|--------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------|
| github.com/alexedwards/scs/pgxstore                           | v0.0.0-20251002162104-209de6e426de   | [MIT](https://raw.githubusercontent.com/alexedwards/scs/209de6e426de9259665975ce16b91331d228f052/LICENSE)                                       |
| github.com/alexedwards/scs/v2                                 | v2.9.1-0.20250927102904-c45a9d145a22 | [MIT](https://raw.githubusercontent.com/alexedwards/scs/c45a9d145a2266eab22fe9ca486b299c1d4220d3/LICENSE)                                       |
| github.com/aws/aws-sdk-go-v2                                  | v1.51.0                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream         | v1.7.29                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/credentials                      | v1.22.1                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/internal/configsources           | v1.5.18                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/internal/endpoints/v2            | v2.8.18                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/internal/v4a                     | v1.5.18                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding | v1.13.30                             | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/internal/checksum        | v1.11.15                             | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/internal/presigned-url   | v1.14.18                             | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/internal/s3shared        | v1.20.14                             | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/s3                       | v1.117.0                             | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/sesv2                    | v1.82.1                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/aws-sdk-go-v2/service/sts                      | v1.57.1                              | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          |
| github.com/aws/smithy-go                                      | v1.31.0                              | [Apache-2.0](https://raw.githubusercontent.com/aws/smithy-go/2994f2be00348510da38c6aef6701c0aa670b606/LICENSE)                                  |
| github.com/coreos/go-oidc/v3                                  | v3.22.0                              | [Apache-2.0](https://raw.githubusercontent.com/coreos/go-oidc/6b5e2102c9c183910b7647644a6a8c9780a42fc7/LICENSE)                                 |
| github.com/emersion/go-ical                                   | v0.0.0-20261112170022-46c5b53a1723   | [MIT](https://raw.githubusercontent.com/emersion/go-ical/46c5b53a1723ee52b423e74f356667bf153f3056/LICENSE)                                      |
| github.com/emersion/go-webdav                                 | v0.8.1                               | [MIT](https://raw.githubusercontent.com/emersion/go-webdav/4a63abdc2d7f1cdd0e05db6132b183d9fc1a8d03/LICENSE)                                    |
| github.com/go-jose/go-jose/v4                                 | v4.1.8                               | [Apache-2.0](https://raw.githubusercontent.com/go-jose/go-jose/b76fc60344da2943e788cb6b122905ebab22dee2/LICENSE)                                |
| github.com/jackc/pgpassfile                                   | v1.0.0                               | [MIT](https://raw.githubusercontent.com/jackc/pgpassfile/99d8e8e28945ffceaf75b0299fcb2bb656b8a683/LICENSE)                                      |
| github.com/jackc/pgservicefile                                | v0.0.0-20240606120523-5a60cdf6a761   | [MIT](https://raw.githubusercontent.com/jackc/pgservicefile/5a60cdf6a76120dc3d5152b95f3b5fd8aa7cc9eb/LICENSE)                                   |
| github.com/jackc/pgx/v5                                       | v5.13.0                              | [MIT](https://raw.githubusercontent.com/jackc/pgx/1e38d71d74e94fd3b35cbe5b3415109a870d5b91/LICENSE)                                             |
| github.com/jackc/puddle/v2                                    | v2.2.3                               | [MIT](https://raw.githubusercontent.com/jackc/puddle/917e9342490a0ce3c9fc0af8f97bca07e89dcfbd/LICENSE)                                          |
| github.com/justinas/nosurf                                    | v1.2.0                               | [MIT](https://raw.githubusercontent.com/justinas/nosurf/ec9bb776d8e5ba9e906b6eb70428f4e7b009feee/LICENSE)                                       |
| github.com/open-feature/go-sdk                                | v1.20.1                              | [Apache-2.0](https://raw.githubusercontent.com/open-feature/go-sdk/d8e05596565e44a06eeb0a733fd3df160aae9b88/LICENSE)                            |
| github.com/open-feature/go-sdk-contrib/providers/from-env     | v0.1.7                               | [Apache-2.0](https://raw.githubusercontent.com/open-feature/go-sdk-contrib/dacb8a2a27cb125cfc9449a4c4b7b27808bf6637/providers/from-env/LICENSE) |
| github.com/teambition/rrule-go                                | v1.8.2                               | [MIT](https://raw.githubusercontent.com/teambition/rrule-go/429348ca4477691b08edb0200b7f837edd32414c/LICENSE)                                   |
| golang.org/x/net                                              | v0.65.0                              | [BSD-3-Clause](https://raw.githubusercontent.com/golang/net/e573c118f8a9bddf68306f814cd38dbe11bf7b10/LICENSE)                                   |
| golang.org/x/oauth2                                           | v0.38.0                              | [BSD-3-Clause](https://raw.githubusercontent.com/golang/oauth2/0f01e8215572819016fac21b005f5f32ba407798/LICENSE)                                |
| golang.org/x/sync                                             | v0.25.0                              | [BSD-3-Clause](https://raw.githubusercontent.com/golang/sync/1f920df1e8fcf601d1aaf0f2ea500e1d2ccce105/LICENSE)                                  |
| golang.org/x/text                                             | v0.45.0                              | [BSD-3-Clause](https://raw.githubusercontent.com/golang/text/6070ac32abcdd1670599eeb3ee4d513c8184a513/LICENSE)                                  |

The upstream license files retain their respective copyright/redistribution
conditions. The combined-runtime packager collects LICENSE, NOTICE and PATENTS
texts from every actually linked module directory and the Go toolchain. No server
binary is deployed by the static Pages artifact. Container validation additionally
checks its base image and tooling before distribution. Dependencies downloaded only for upstream
tests/tools are not represented as linked application runtime code here.

The module pins patched Go 1.27.5. CI verifies checksums and runs the actual graph
through pinned govulncheck 1.8.0; a successful scan means no reported reachable
vulnerability, not immunity from future advisories. Database CI uses disposable
PostgreSQL 17.11 with a digest-pinned official image, never a production database.

SCS supplies opaque sessions with its maintained pgx/v5 store, not an application
reimplementation of session cryptography. The application explicitly rotates and
destroys tokens, hashes stored tokens and checks current membership on each request.
SCS is pinned to upstream revision c45a9d1 because no tagged release contains its
memstore fix: the revision creates the default in-memory store's stop channel before
starting its cleanup worker, so the browser can stop that unused worker immediately
without a data race. Move to the first tagged release that contains c45a9d1.
Nosurf 1.2.0 is the upstream-patched version for
[CVE-2025-46721](https://github.com/justinas/nosurf/security/advisories/GHSA-w9hf-35q4-vcjw).
Every state-changing handler requires its token; origin checks alone are insufficient.
No direct Google/Microsoft SDK or paid identity service is added.

The from-env provider was assessed on 13 October 2026. Its maintained JSON
evaluation is process-local and uncached; its minimum SDK version does not
downgrade the application's locked SDK. The application adds a bounded staging
lifetime, not a replacement flag parser. The actual linked notice collector
includes this provider's Apache-2.0 license in distributed packages.
