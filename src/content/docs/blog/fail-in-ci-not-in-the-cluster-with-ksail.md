---
title: "Fail in CI, Not in the Cluster: Checking a GitOps Repo the Way Kyverno and Flux Will"
date: 2026-12-16
authors:
  - devantler
tags:
  - kubernetes
  - gitops
  - kyverno
  - flux
  - ksail
description: Manifests that pass a schema check can still be rejected by your own Kyverno policies after Flux applies them. KSail's workload validate now runs those policies offline, as Flux would apply your repo, so the failure shows up in the pull request.
excerpt: A green pull request can still fail at Flux reconcile when Kyverno rejects it. Here is what KSail's offline policy checks catch, what they cannot, and a CI gate to copy.
cover:
  alt: Illustration of paper sheets passing an inspection gate on a workshop rail, with one sheet set aside in a tray
  image: ../../../assets/editorial/journal-gitops-checks.webp
---

A manifest can pass every schema check and still never run. Your cluster's Kyverno policy rejects it at admission, after the pull request is merged and Flux tries to apply it. The pull request was green; the failure shows up later, in a reconciliation error someone has to go and find.

[KSail](https://ksail.devantler.tech/) is my CLI for creating Kubernetes clusters and delivering workloads to them with GitOps.
Since August, most of the work on it has gone into closing that gap: `ksail workload validate` now evaluates your repository's own Kyverno policies offline, against the manifests as Flux would build and apply them. This post shows what that catches, where its limits are, and how to make it a CI gate.

> [!NOTE]
> The commands and output in this post are from KSail v7.217.13 (checked on 16 December 2026).

## Install

KSail is a single binary for Linux and Apple Silicon macOS (Windows through WSL2):

```bash
brew install --cask devantler-tech/tap/ksail
# or, with a checksum-verified install script
curl -fsSL https://github.com/devantler-tech/ksail/releases/latest/download/install.sh | sh
```

Everything below runs without a cluster or Docker. The schema check downloads each resource kind's schema the first time it sees that kind, then caches it. To work fully offline, run `ksail workload validate` once with network access first.

## A policy rejection, caught on a laptop

Here is a tiny repository: a Deployment, and a Kyverno policy that requires each image under `containers` to be pinned: a tag other than `latest`, or a digest. Init containers would need a pattern of their own.
It is a simple pattern match, so an untagged image from a registry with a port, such as `registry.local:5000/web`, still passes it; a stricter check belongs in a CEL policy. The policy matches Pods; Kyverno's autogen applies it to Deployments too.

```yaml title="k8s/disallow-latest-tag.yaml"
apiVersion: kyverno.io/v1
kind: ClusterPolicy
metadata:
  name: disallow-latest-tag
spec:
  rules:
    - name: require-pinned-image
      match:
        any:
          - resources:
              kinds: [Pod]
      validate:
        failureAction: Enforce
        message: "Pin the image to a version; ':latest' is not allowed."
        pattern:
          spec:
            containers:
              - image: "*:* & !*:latest"
```

```yaml title="k8s/web.yaml"
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
spec:
  replicas: 2
  selector:
    matchLabels: { app: web }
  template:
    metadata:
      labels: { app: web }
    spec:
      containers:
        - name: web
          image: nginx:latest
```

A `kustomization.yaml` lists both files. The manifests are schema-valid, so kubeconform alone would pass them. Now validate with the policies:

```console
$ ksail workload validate ./k8s --kyverno-policies
🔨 Building kustomizations...
✔ k8s built
✔ 1 kustomizations built
✅ Validating kustomizations...
✔ k8s validated
✔ 1 kustomizations validated
🛡️ Evaluating Kyverno policies...
✗ k8s failed
✗ 1 failed
✗ kyverno policy evaluation failed: run validation group: k8s: kyverno policy violation:
    policy "disallow-latest-tag" rule "autogen-require-pinned-image" failed for Deployment/default/web (in <repo>/k8s): validation error: Pin the image to a version; ':latest' is not allowed. rule autogen-require-pinned-image failed at path /spec/template/spec/containers/0/image/
```

The command exits with status 1, so a CI job fails right there. An image with no tag at all, such as `nginx`, fails the same way. Pin the image to `nginx:1.29.3`, or to a digest, and the same command passes and exits 0. (I shortened the path in the output above.)

If your `ksail.yaml` sets `spec.cluster.policyEngine` to Kyverno, you do not need the flag: policy checks are on by default.

## Checked as Flux will apply it

A real GitOps repository is rarely one folder. Flux Kustomizations point at paths, add a target namespace, patches, images and components, and apply the result as a service account. A policy that passes against the raw folder can fail against what Flux actually applies.

When your repository contains Flux Kustomizations that read its own `flux-system` source, `workload validate` follows them.
It builds each `spec.path` the way Flux builds it, sets `commonMetadata` on every object, and evaluates admission as the Kustomization's `serviceAccountName`, or as the kustomize-controller when none is set. A folder that no Kustomization applies is reported as unbound instead of being silently checked out of context.

It covers Kyverno's validate rules: `ClusterPolicy` and `Policy`, and the CEL-based `ValidatingPolicy` and `NamespacedValidatingPolicy`. What it cannot do offline, it says so:

- A `ValidatingPolicy` that calls the http library, or a CEL lookup of cluster, registry or global-context data, cannot be evaluated offline.
- A classic policy's Kubernetes `apiCall` context needs a reviewed fixture of responses (`--kyverno-api-call-responses`). A missing response fails closed; it never reaches a live cluster.
- A rule the cluster would enforce fails validation. An audit-only failure, or a rule that cannot be evaluated offline, is a warning.

## When offline is not enough

Some rejections only happen against a real API server: a webhook from an operator, a CRD's own validation, or a policy shipped inside a Helm chart. For those there is an experimental mode:

```bash
ksail workload validate ./k8s --ephemeral
```

It runs the offline checks first and stops there if they fail. Otherwise it creates a throwaway Kind cluster (this needs Docker), installs the Helm charts your repository declares, and submits your resources through server-side apply.
The admission phase has a ten-minute deadline, and the cluster is always deleted afterwards. `--ephemeral-children` also checks a snapshot of what controllers create from your workloads. That snapshot is bounded: it does not prove an operator has finished converging.

## A gate in CI

Offline validation needs only the binary. In GitHub Actions:

```yaml title=".github/workflows/validate.yaml"
name: Validate
on: pull_request
jobs:
  validate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - name: Install KSail
        run: |
          curl -fsSL https://github.com/devantler-tech/ksail/releases/latest/download/install.sh | KSAIL_INSTALL_DIR="$HOME/.local/bin" sh
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"
      - name: Check schemas and Kyverno policies
        run: ksail workload validate ./k8s --kyverno-policies
      - name: Security scan
        run: ksail workload scan ./k8s --compliance-threshold 80
```

`workload scan` runs Kubescape offline against the rendered manifests and prints a compliance score. The example repository above scores 60%, because the container may run as root, so `--compliance-threshold 80` fails the job until that is fixed. Pick a threshold your repository meets today and raise it over time.

## Also new since August

- **Secret-less Flux webhooks.** `ksail workload gen receiver` writes a Flux 2.9 Receiver that GitHub Actions calls with its OIDC token, so the reconcile starts right after merge with no shared secret. See the [receiver reference](https://ksail.devantler.tech/cli-flags/workload/workload-gen-receiver/).
- **Bring your own model.** `ksail open chat` works with OpenAI, Anthropic, Gemini, Azure OpenAI, OpenRouter or a local Ollama model, not only GitHub Copilot. See [AI chat](https://ksail.devantler.tech/integrations/ai-chat/).
- **EKS upgrades, behind a switch.** `ksail cluster update` can move an EKS control plane up one minor version when you opt in. It is experimental and off by default. See [EKS](https://ksail.devantler.tech/distributions/eks/).

## Try it

Point it at a repository you already have: `ksail workload validate <path> --kyverno-policies`. The [validation guide](https://ksail.devantler.tech/configuration/workload-validate/) covers schema handling and Flux substitutions in depth, and [ephemeral admission](https://ksail.devantler.tech/guides/ephemeral-admission/) covers the experimental mode.

KSail is source-available under the PolyForm Shield licence, free to use for your own clusters ([why I chose it](https://devantler.tech/blog/why-i-chose-the-polyform-shield-license-for-ksail/)). If it catches something for you, or misses something it should have caught, [open an issue](https://github.com/devantler-tech/ksail/issues) or star the [repository](https://github.com/devantler-tech/ksail) so others can find it.
