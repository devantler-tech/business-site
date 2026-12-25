---
title: "Kyverno 1.20 Stops Running ClusterPolicy: Check the Replacements First"
date: 2027-01-19
draft: true
authors:
  - devantler
tags:
  - kubernetes
  - gitops
  - kyverno
  - ksail
description: Kyverno 1.20 no longer runs ClusterPolicy. A rewritten policy can pass its tests without protecting anything. Here are two mistakes to look for, with output you can reproduce.
excerpt: Kyverno 1.20 no longer runs ClusterPolicy. A rewritten policy can pass its tests and still protect nothing. Here are two mistakes to look for before you upgrade.
cover:
  alt: Illustration of an old brass key and its new copy side by side on a workshop table
  image: ../../../assets/editorial/journal-kyverno-replacements.webp
---

Kyverno 1.20 no longer runs `ClusterPolicy`. The [release announcement](https://kyverno.io/blog/2026/11/12/announcing-kyverno-release-1.20/) says that the old policies stay in the cluster after the upgrade, but nothing enforces them. The Helm chart stops the upgrade while it finds old policies, unless you tell it to continue. An install from plain YAML manifests is not stopped.

So each one has to be rewritten as a newer kind, such as `ValidatingPolicy`. I have been doing that since October for the cluster behind my own services, which had 49 of them. Rewriting is the easy part. The hard part is knowing that the new policy still refuses what the old one did.

> [!NOTE]
> The output in this post is from Kyverno CLI 1.20.0 and KSail 7.221.1, checked on 25 December 2026.

## The old policy

This one requires a `team` label on every Deployment:

```yaml title="old.yaml"
apiVersion: kyverno.io/v1
kind: ClusterPolicy
metadata:
  name: require-team-label
spec:
  rules:
    - name: team
      match:
        any:
          - resources:
              kinds: [Deployment]
      validate:
        failureAction: Enforce
        message: Every Deployment needs a team label.
        pattern:
          metadata:
            labels:
              team: "?*"
```

And this is my first rewrite:

```yaml title="policy.yaml"
apiVersion: policies.kyverno.io/v1
kind: ValidatingPolicy
metadata:
  name: require-team-label
spec:
  validationActions: [Deny]
  matchConstraints:
    resourceRules:
      - apiGroups: [apps]
        apiVersions: [v1]
        operations: [CREATE, UPDATE]
        resources: [deployments]
  validations:
    - expression: "'team' in object.metadata.?labels.orValue({})"
      message: Every Deployment needs a team label.
```

It refuses a Deployment without the label and accepts one with it. It is still wrong.

## Mistake 1: the new rule accepts more

The pattern `?*` means at least one character. My rewrite only asks whether the label exists, so `team: ""` was refused before and is accepted now.

The fix is to compare the value:

```yaml
    - expression: "object.metadata.?labels.?team.orValue('') != ''"
```

You find this kind of mistake by giving the same resources to both policies: one that is fine, one that is clearly wrong, and one on the edge. The Kyverno 1.20 CLI refuses to load a `ClusterPolicy`, so use a 1.19 CLI for the old one.

[KSail](https://ksail.devantler.tech/), my CLI for Kubernetes clusters and GitOps, can also do it. This version uses the Kyverno 1.19 engine, which still runs both kinds. Put one policy at a time in a folder with the Deployment, and list both in a `kustomization.yaml`. KSail only runs the policies on a folder that has one:

```yaml title="k8s/kustomization.yaml"
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - policy.yaml
  - web.yaml
```

```bash
ksail workload validate ./k8s --kyverno-policies
```

The output must contain the line `Evaluating Kyverno policies...`. Without it, no policy ran.

| Deployment | Old policy | First rewrite | Fixed rewrite |
| --- | --- | --- | --- |
| `team: web` | accepted | accepted | accepted |
| no label | refused | refused | refused |
| `team: ""` | refused | **accepted** | refused |

## Mistake 2: the test passes, but the policy never ran

Say the policy should only apply in namespaces labeled `tier: prod`:

```yaml
  matchConstraints:
    namespaceSelector:
      matchLabels:
        tier: prod
```

The test has two Deployments, `good` with the label and `bad` without it:

```yaml title="kyverno-test.yaml"
apiVersion: cli.kyverno.io/v1alpha1
kind: Test
metadata:
  name: require-team-label
policies:
  - policy.yaml
resources:
  - resources.yaml
results:
  - policy: require-team-label
    kind: Deployment
    resources: [shop/good]
    result: pass
  - policy: require-team-label
    kind: Deployment
    resources: [shop/bad]
    result: fail
```

Everything is green:

```console
$ kyverno test .
│ ID │ POLICY             │ RULE │ RESOURCE                     │ RESULT │ REASON   │
│ 1  │ require-team-label │      │ apps/v1/Deployment/shop/good │ Pass   │ Excluded │
│ 2  │ require-team-label │      │ apps/v1/Deployment/shop/bad  │ Pass   │ Excluded │

Test Summary: 2 tests passed and 0 tests failed
```

Look at the last column. `Excluded` means that the policy skipped the resource. The CLI does not know the labels of the `shop` namespace, so it checked nothing, and it still counted the test as passed. Adding the `Namespace` to the test's resources does not help. The labels belong in a values file:

```yaml title="values.yaml"
apiVersion: cli.kyverno.io/v1alpha1
kind: Values
metadata:
  name: values
namespaceSelector:
  - name: shop
    labels:
      tier: prod
```

Add `variables: values.yaml` to the test, and both rows say `Ok`. Now the test means something.

To keep it that way, let CI fail when a row is excluded:

```bash
set -eo pipefail
kyverno test . --remove-color | tee test.log
if grep -q Excluded test.log; then
  echo "A policy skipped a resource that a test expects it to check."
  exit 1
fi
```

If some of your tests expect a resource to be skipped, keep those in a folder of their own, outside this check.

KSail does not pass this case silently either. It warns that the policy was `not evaluable offline`, because it does not know the namespace's labels. The command still exits with status 0, so read the warnings.

## Before you upgrade

1. List what is left. Cleanup policies and policy exceptions of the old kind stop working too:

   ```bash
   kubectl get -A clusterpolicies.kyverno.io,policies.kyverno.io,policyexceptions.kyverno.io,cleanuppolicies.kyverno.io,clustercleanuppolicies.kyverno.io
   ```

2. Write a test for each old policy before you rewrite it, with something it must refuse and something it must accept. Run it with a 1.19 CLI.
3. Point the test at the new policy, and check that every row says `Ok`. Keep the resources and the expected results. In the result rows, remove the name of the old rule.
4. Add the new policy and remove the old one in the same change.
5. Upgrade when the list is empty.

Policies that create resources, such as a default network policy for each namespace, need more care. Find out what happens to the resources the old policy made before you delete it.

Kyverno's [migration guide](https://kyverno.io/docs/guides/migration-to-cel/) shows how each old field maps to the new kinds. If you find another mistake that tests miss, [tell me about it](https://github.com/devantler-tech/ksail/discussions).
