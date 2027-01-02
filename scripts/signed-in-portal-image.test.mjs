import assert from "node:assert/strict";
import test from "node:test";
import { resolvePortalImage } from "./signed-in-portal-image.mjs";

const digest = `sha256:${"a1".repeat(32)}`;

test("the signed-in walk keeps the positional release and local PR image versions", () => {
  for (const version of ["3.178.0", "0.0.0"]) {
    assert.deepEqual(resolvePortalImage([version]), {
      image: `ghcr.io/devantler-tech/business-site:${version}`,
      label: version,
    });
  }
});

test("the signed-in walk pins a candidate to its exact digest in the fixed repository", () => {
  assert.deepEqual(resolvePortalImage(["--candidate-digest", digest]), {
    image: `ghcr.io/devantler-tech/business-site@${digest}`,
    label: `candidate ${digest}`,
  });
});

test("the signed-in walk rejects absent, malformed and mixed image arguments", () => {
  for (const args of [
    [],
    ["--candidate-digest"],
    ["--candidate-digest", ""],
    ["--candidate-digest", digest.slice(0, -1)],
    ["--candidate-digest", `${digest}a`],
    ["--candidate-digest", digest.toUpperCase()],
    ["--candidate-digest", `sha256:${"A1".repeat(32)}`],
    ["--candidate-digest", `${digest}\n`],
    ["--candidate-digest", `registry.example/portal@${digest}`],
    ["--candidate-digest", "1.2.3"],
    ["--candidate-digest", digest, "1.2.3"],
    ["1.2.3", "--candidate-digest", digest],
    ["1.2.3", "4.5.6"],
    ["1.2.3-rc.1"],
    [digest],
    ["latest"],
  ]) {
    assert.throws(() => resolvePortalImage(args), /Name one portal version or use --candidate-digest/, JSON.stringify(args));
  }
});
