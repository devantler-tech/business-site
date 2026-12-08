# Portal quality checks

The linters and scanners that run on the Go module, and the optional full quality
check. The required test commands are in [AGENTS.md](AGENTS.md#toolchain-and-tests).

The separate template-quality step uses HTMLHint 1.9.2 and keeps all 23 pinned
default rules; only the literal Go field `.Request.Product` is allowed through
the attribute-case rule. Actual rendered offering selections are tested in EN/DA.
Revive retains its selected-file batch and default rules with package context
prepended; test all selected files and a genuine missing-package-comment control.
MegaLinter's supported executable override runs pinned golangci-lint 2.14.0 using
the declared compiler, preserving its native rules, project scope and fix mode.
The analyzer regression exercises all actual module packages and a genuine format
diagnostic against the pinned container's rule snapshot; native container proof is
still separate. Never replace it with a disabled scanner or ignored failures.
OSV's supported executable override rebuilds the same scanner version with the
module-selected stable compiler before analysis. Preserve its complete target,
arguments and exit status; run `bash scripts/scan-go-source.test.sh` from the
repository root. A compiler-selection or analysis error is never a clean scan.
Lychee's test-only preprocessor renders all five actual private templates in EN/DA.
It checks effective form methods against the production route registrations and
canonical public/private boundary, and exercises actual asset handlers. Ordinary
public links and documents retain normal Lychee checking; no status is exempted.
Run `bash scripts/portal-links-preprocess.test.sh`; `--native` additionally requires
the actual Lychee executable and checks a broken public link and adapter failure.
Rendered route contracts are not authenticated browser, database or live proof.
The CSpell glossary records audited current Danish UI copy and technical names;
it is not a complete Danish dictionary. Keep default checking enabled and reject
English/Danish typos. Three exact encoded paths are scoped only to their actual
refusal fixture, never admitted as ordinary words or whole-file exclusions.
The credential scanner retains its complete recommended preset. Only nine fully
anchored fictional database strings are recognized; altered host, password, role
or database still fails. Preserve the independent private-key control and never
print source content or detected credential values in test diagnostics. The
pinned upstream detector itself does not report every placeholder or repeated
password; the regression is not a claim to overcome that upstream limitation.

From the repository root, the optional full quality check is
`bash scripts/check-portal-quality.sh`. It requires Go 1.27.4 and golangci-lint
2.14.0 built with Go 1.27.4 before invoking the entire module's default linter set.
`--no-config` ignores ambient configuration so local suppressions cannot hide findings.
The display limits expose all diagnostics; never use a reduced delta as a full
clean verdict, deduplicate findings sharing a line or silence a rule. Fixture cleanup
errors fail tests; intentional best-effort production cleanup must explain its
resource lifecycle at the call.
