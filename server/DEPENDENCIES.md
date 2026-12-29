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
The YAML reader was reviewed on 29 December 2026, when the portal first read a file from a
repository. The files that came from a C library are MIT, the rest is Apache-2.0.
Packaging verifies this table against the executable before distributing it. The last
column is a checksum over the license, notice, copying and patent files in the module's
root folder, so a new version passes while those files are unchanged. An added or removed
module, or a changed file, fails until someone reviews it: read the difference, then copy
the reported checksum here. Each link shows the reviewed text at the revision where it was
reviewed. The version in use is in `go.mod`.
This is an engineering inventory, not Danish legal clearance or a new
license for Devantler Tech's application. The application remains governed by
its repository's own terms. No hosted service or paid enrollment is introduced.

| Compiled module                                               | Upstream license                                                                                                                                | License files (SHA-256)                                          |
|---------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------|------------------------------------------------------------------|
| github.com/alexedwards/scs/pgxstore                           | [MIT](https://raw.githubusercontent.com/alexedwards/scs/209de6e426de9259665975ce16b91331d228f052/LICENSE)                                       | aa097fa4ee82d4d903a3e155aaad9de8216166ffff9837e913c356005a3ee5cb |
| github.com/alexedwards/scs/v2                                 | [MIT](https://raw.githubusercontent.com/alexedwards/scs/c45a9d145a2266eab22fe9ca486b299c1d4220d3/LICENSE)                                       | aa097fa4ee82d4d903a3e155aaad9de8216166ffff9837e913c356005a3ee5cb |
| github.com/aws/aws-sdk-go-v2                                  | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | cf57bdcc975e67a7a602e1b9bbc1776b52f9b8ccc38d81e6fb947dfb0d32405b |
| github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream         | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/credentials                      | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/internal/configsources           | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/internal/endpoints/v2            | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/internal/v4a                     | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/internal/checksum        | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/internal/presigned-url   | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/internal/s3shared        | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/s3                       | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/314124203762b91e652035352c59b22dc6edfd8d/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/sesv2                    | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/aws-sdk-go-v2/service/sts                      | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/32a04c6505238a92bfca54d93c8f028d7c14759b/LICENSE.txt)                          | 2384c4f9c14caad74a8891b8952a0342b4e4019bd11636ee56c830313f04e31e |
| github.com/aws/smithy-go                                      | [Apache-2.0](https://raw.githubusercontent.com/aws/smithy-go/2994f2be00348510da38c6aef6701c0aa670b606/LICENSE)                                  | f0c553c9cefbdd9181bb91625d391b0638f7ba2624eae0c9233861cdbd4ac077 |
| github.com/coreos/go-oidc/v3                                  | [Apache-2.0](https://raw.githubusercontent.com/coreos/go-oidc/6b5e2102c9c183910b7647644a6a8c9780a42fc7/LICENSE)                                 | 2c6940d3f07a2b1800e7654c97a95f6c2354b643bb3a659f06a418b6be36f359 |
| github.com/emersion/go-ical                                   | [MIT](https://raw.githubusercontent.com/emersion/go-ical/46c5b53a1723ee52b423e74f356667bf153f3056/LICENSE)                                      | 065004dc934fd7ecf2f860469011b695f16d8e7770a4ac9889f0c01072111b05 |
| github.com/emersion/go-webdav                                 | [MIT](https://raw.githubusercontent.com/emersion/go-webdav/4a63abdc2d7f1cdd0e05db6132b183d9fc1a8d03/LICENSE)                                    | 0b7aaca5603814237f6e31b7a5be135d7d3af10ef1ab701a87d983d67896b180 |
| github.com/go-jose/go-jose/v4                                 | [Apache-2.0](https://raw.githubusercontent.com/go-jose/go-jose/b76fc60344da2943e788cb6b122905ebab22dee2/LICENSE)                                | 25c5f3e67dc702a5e86874e44be3188b829118e5dbce9145ac4cd426cdaf7c12 |
| github.com/jackc/pgpassfile                                   | [MIT](https://raw.githubusercontent.com/jackc/pgpassfile/99d8e8e28945ffceaf75b0299fcb2bb656b8a683/LICENSE)                                      | ac4502fa7a9033dd252e512135b1ae151ab1570e5f9101c3c24c76fee6ba5a27 |
| github.com/jackc/pgservicefile                                | [MIT](https://raw.githubusercontent.com/jackc/pgservicefile/5a60cdf6a76120dc3d5152b95f3b5fd8aa7cc9eb/LICENSE)                                   | 05f43f54532aaca2067fdfb85e329aa727605b49a9486833c9ca69d87eaf5d08 |
| github.com/jackc/pgx/v5                                       | [MIT](https://raw.githubusercontent.com/jackc/pgx/1e38d71d74e94fd3b35cbe5b3415109a870d5b91/LICENSE)                                             | 09a2a4dcb0010f332a4fcc10dcc5fc2c82bede1fd37002abd7e612130d0dcb7a |
| github.com/jackc/puddle/v2                                    | [MIT](https://raw.githubusercontent.com/jackc/puddle/917e9342490a0ce3c9fc0af8f97bca07e89dcfbd/LICENSE)                                          | e4c7cf489c6a2f263014dd810dd3e52cb5cc99b8ff99784accae5ccd9aae3b46 |
| github.com/justinas/nosurf                                    | [MIT](https://raw.githubusercontent.com/justinas/nosurf/ec9bb776d8e5ba9e906b6eb70428f4e7b009feee/LICENSE)                                       | 3fbc2c677dafb70afeac4875cf720bda0172a38b2493ad8bd20d0307a1586615 |
| github.com/open-feature/go-sdk                                | [Apache-2.0](https://raw.githubusercontent.com/open-feature/go-sdk/d8e05596565e44a06eeb0a733fd3df160aae9b88/LICENSE)                            | 0cc0abd999ea8aa23d213db3d5a35212bbf08d2c5dacb91817bca0ccea2c86fa |
| github.com/open-feature/go-sdk-contrib/providers/from-env     | [Apache-2.0](https://raw.githubusercontent.com/open-feature/go-sdk-contrib/dacb8a2a27cb125cfc9449a4c4b7b27808bf6637/providers/from-env/LICENSE) | 0cc0abd999ea8aa23d213db3d5a35212bbf08d2c5dacb91817bca0ccea2c86fa |
| github.com/teambition/rrule-go                                | [MIT](https://raw.githubusercontent.com/teambition/rrule-go/429348ca4477691b08edb0200b7f837edd32414c/LICENSE)                                   | 81dc2bd2be543a1a86048c76fbf68a0d6275017e02c7e198c81f9069865d9006 |
| go.yaml.in/yaml/v3                                            | [MIT and Apache-2.0](https://raw.githubusercontent.com/yaml/go-yaml/5a62aba63b773192cd10ab954e21e143d7b00c7a/LICENSE)                           | da85291f82ed65b17493561eebb1b4f938ec3a22d0bb01dabe40b663ea64dd49 |
| golang.org/x/net                                              | [BSD-3-Clause](https://raw.githubusercontent.com/golang/net/e573c118f8a9bddf68306f814cd38dbe11bf7b10/LICENSE)                                   | 69f14fd4828c07766b8d50017af205ed153189e16f167f0598e9c04047707d57 |
| golang.org/x/oauth2                                           | [BSD-3-Clause](https://raw.githubusercontent.com/golang/oauth2/0f01e8215572819016fac21b005f5f32ba407798/LICENSE)                                | 8e4f9ed8d623d776966bdaf9b44d458ea2cbf86dafb343c9d259066d2d8b6c1b |
| golang.org/x/sync                                             | [BSD-3-Clause](https://raw.githubusercontent.com/golang/sync/1f920df1e8fcf601d1aaf0f2ea500e1d2ccce105/LICENSE)                                  | 69f14fd4828c07766b8d50017af205ed153189e16f167f0598e9c04047707d57 |
| golang.org/x/text                                             | [BSD-3-Clause](https://raw.githubusercontent.com/golang/text/6070ac32abcdd1670599eeb3ee4d513c8184a513/LICENSE)                                  | 69f14fd4828c07766b8d50017af205ed153189e16f167f0598e9c04047707d57 |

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
