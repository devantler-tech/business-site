---
title: "How My Agentic Engineer Turns Problems into Proved Working Solutions"
date: 2026-08-26
authors:
  - devantler
tags:
  - ai
  - agentic-engineering
  - automation
  - github
  - testing
  - developer-experience
description: A concrete look at the research, task selection, implementation, testing, and verification loop I use for agentic engineering across a portfolio.
excerpt: The useful unit of autonomous engineering is not a generated pull request. It is a problem understood, a change verified, and an outcome proved.
cover:
  alt: Illustration of a finished workpiece checked in a test fixture beside a caliper
  image: ../../../assets/editorial/journal-proved-work.webp
---

Getting an AI agent to write code is the easy part. The difficult part is making sure it works on the right problem, changes the right thing, and produces evidence strong enough to call the result complete.

I use a scheduled **Agentic Engineer** across the Devantler Tech portfolio. It keeps products healthy, moves their roadmaps forward, and works through GitHub Issues and pull requests like another engineer would. The process is designed around one distinction: activity is not an outcome.

An open pull request is activity. Green CI is useful evidence. The outcome is a working solution that resolves the problem that started the work.

This post shows [the process](#the-process) step by step and explains why I structured the loop this way.

## The unit of work is a proved outcome

Autonomous agents are naturally rewarded by visible output: a commit, an issue, a pull request, or a comment. Those artifacts are useful, but they can also create the appearance of progress without changing the product for the better.

I therefore frame the work in three categories:

1. **Problem** — research the product, survey its current state, and identify a reproducible issue.
2. **Solution** — select an actionable task, implement it, test it, review it, and verify the exact proposed change.
3. **Outcome** — deliver the change, confirm the behavior, and close the issue with evidence.

The categories are containers. The numbered activities are the actual process.

## The process

Read the numbered arrows down **Problem**, upward through **Solution**, and then down **Outcome**. The outer boxes only categorize the work; the activities form the actual sequence.

```mermaid
%%{init: {
  "theme": "base",
  "themeVariables": {
    "background": "#ffffff",
    "fontFamily": "Arial, Helvetica, sans-serif",
    "fontSize": "17px",
    "lineColor": "#64748b",
    "primaryTextColor": "#0f172a"
  },
  "themeCSS": ".nodeLabel, .edgeLabel, .blockLabel { font-family: Arial, Helvetica, sans-serif !important; } .flowchart-link { stroke: #475569 !important; stroke-width: 3px !important; } .arrowMarkerPath { fill: #475569 !important; stroke: #475569 !important; }",
  "block": {"padding": 24}
}}%%

block-beta
  columns 20

  block:Problem:6
    columns 1
    PH["<b>PROBLEM</b>"]
    P1["<b>1. Research the product and context</b><br/>Docs · roadmap · code · release notes"]
    P2["<b>2. Survey the current state</b><br/>GitHub API · CI · logs · monitoring"]
    P3["<b>3. Reproduce and record the issue</b><br/>GitHub Issues · Project board"]
  end

  space

  block:Solution:6
    columns 1
    SH["<b>SOLUTION</b>"]
    S5["<b>8. Verify the exact change</b><br/>GitHub Actions · required checks · exact head"]
    S4["<b>7. Review the proposed change</b><br/>AI review · optional human steering"]
    S3["<b>6. Test against the identified issue</b><br/>Unit · integration · end-to-end · security"]
    S2["<b>5. Implement an isolated change</b><br/>Git worktree · branch · feature flag"]
    S1["<b>4. Finish first, then select by value</b><br/>Live breakage → started work → critical obligations<br/>Ready work → refinement"]
  end

  space

  block:Outcome:6
    columns 1
    OH["<b>OUTCOME</b><br/>Proved working solution"]
    O1["<b>9. Deliver the verified change</b><br/>Merge · release · deploy"]
    O2["<b>10. Confirm the original issue is solved</b><br/>Runtime or user evidence"]
    O3["<b>11. Close with proof</b><br/>Issue · PR · evidence feeds the next cycle"]
  end

  P1 --> P2
  P2 --> P3
  P3 --> S1
  S1 --> S2
  S2 --> S3
  S3 --> S4
  S4 --> S5
  S5 --> O1
  O1 --> O2
  O2 --> O3

  style P1 fill:#ffffff,stroke:#e11d48,stroke-width:2px,color:#4c0519
  style P2 fill:#ffffff,stroke:#e11d48,stroke-width:2px,color:#4c0519
  style P3 fill:#ffffff,stroke:#e11d48,stroke-width:2px,color:#4c0519
  style S1 fill:#ffffff,stroke:#2563eb,stroke-width:2px,color:#172554
  style S2 fill:#ffffff,stroke:#2563eb,stroke-width:2px,color:#172554
  style S3 fill:#ffffff,stroke:#2563eb,stroke-width:2px,color:#172554
  style S4 fill:#ffffff,stroke:#2563eb,stroke-width:2px,color:#172554
  style S5 fill:#ffffff,stroke:#2563eb,stroke-width:2px,color:#172554
  style O1 fill:#ffffff,stroke:#059669,stroke-width:2px,color:#064e3b
  style O2 fill:#ffffff,stroke:#059669,stroke-width:2px,color:#064e3b
  style O3 fill:#ffffff,stroke:#059669,stroke-width:2px,color:#064e3b
  style PH fill:#ffe4e6,stroke:#e11d48,stroke-width:0px,color:#881337
  style SH fill:#dbeafe,stroke:#2563eb,stroke-width:0px,color:#172554
  style OH fill:#d1fae5,stroke:#059669,stroke-width:0px,color:#064e3b
  style Problem fill:#fff5f6,stroke:#e11d48,stroke-width:3px
  style Solution fill:#f3f7ff,stroke:#2563eb,stroke-width:3px
  style Outcome fill:#f1fbf6,stroke:#059669,stroke-width:3px
```

## Problem means discovery work

In this model, “Problem” is not a vague pain statement at the left side of a slide. It is a sequence of engineering activities.

The agent first reads the product's documentation, roadmap, code, and release history. It then surveys present state through the GitHub API, CI, logs, monitoring, open pull requests, and existing ownership claims. Only then does it reproduce and record an issue.

That ordering matters. Without it, an agent can fix a symptom that another change already addresses, open a duplicate issue, or select work that is blocked by a dependency it never inspected.

GitHub Issues and the portfolio Project board are not the source of truth for whether the product works. They are the durable surfaces where a researched problem, its priority, and its ownership become visible.

## Solution starts with selection, not code

The agent first addresses live breakage, then finishes work already started, including open pull requests and
due verification. Critical obligations come next, followed by value-prioritized Ready work and refinement. An
ordinary bug or security label does not make a task urgent. New work is chosen for its outcome, risk and cost
of waiting within available delivery capacity; age breaks comparable ties and helps identify neglected work.
The agent never descends while a higher rung still has actionable work, and it checks whether another engineer
already owns the same artifact.

Implementation happens in an isolated Git worktree and branch. That is essential when multiple agents work concurrently: isolation is what turns parallelism from a race into separate, reviewable changes.

Testing is tied back to the issue. A focused regression test proves the reported failure has changed; the repository's wider unit, integration, end-to-end, lint, and security checks look for collateral damage.

The change then moves through a draft pull request, required AI review, optional human steering, and GitHub Actions. Draft status is useful because it exposes the work without claiming readiness.

## Verification belongs to the exact change

One of the most important details is also one of the easiest to lose: evidence belongs to a specific commit.

If a review examined commit A and the branch now points at commit B, the review is historical evidence. The same is true for tests and security checks. My process re-reads the current pull-request head and verifies that the checks, reviews, and merge decision all refer to that exact change.

This prevents a common failure mode where an agent fixes one finding, pushes a new commit, and then treats the previous green state as if it automatically covered the new code.

## Outcome requires delivery and confirmation

A merged change may still fail to solve the product problem. Configuration can be accepted by CI but rejected by a live control plane. A release can complete while the user-facing behavior remains broken. A static change can be correct without proving that a runtime recovered.

The outcome stage therefore has three activities:

1. Deliver the verified change through the normal merge, release, or deployment path.
2. Confirm the original issue using runtime, user, or other product-level evidence.
3. Record that proof on the issue and pull request before closing the work.

The required evidence depends on the change. Static documentation does not need production telemetry. A runtime-sensitive fix does. When the needed deployment fact is unavailable, the honest state is incomplete—not “probably working.”

## Tools have separate responsibilities

The process works because no single tool is asked to prove everything.

- **Documentation, roadmaps, code, and release notes** establish intent and context.
- **GitHub Issues and Projects** make researched problems, priorities, and ownership durable.
- **Worktrees and branches** isolate implementation.
- **Pull requests and reviews** expose the exact proposed change to judgment.
- **GitHub Actions** provides deterministic build, test, lint, and security evidence.
- **Runtime and user signals** establish whether delivery produced the intended behavior.

Separating those responsibilities also makes missing evidence visible. Green CI cannot silently substitute for runtime verification, and an open issue cannot substitute for a reproduced problem.

## The trade-off is deliberate friction

This process is slower than asking an agent to generate a patch and merge it immediately. It spends time on research, ownership checks, isolated work, review, and evidence collection.

That friction is intentional. It reduces duplicate work, stale approvals, unsafe concurrency, and changes that are technically green but operationally unproved. It also makes the stopping point clearer: the work ends when the solution is proved, not when the agent runs out of actions to take.

The loop then begins again. Evidence from the completed issue becomes context for the next survey, and the portfolio's live state determines what deserves attention next.

## Explore the implementation

The portable role and procedures live in the source-available <a href="https://github.com/devantler-tech/agent-plugins/tree/main/plugins/agentic-engineering">Agentic Engineering plugin</a>. The deployment-specific portfolio contract is visible in the monorepo's [AGENTS.md](https://github.com/devantler-tech/monorepo/blob/main/AGENTS.md).

If you are building a similar workflow, start by defining what evidence closes the loop for your product. The agent, model, and scheduler matter, but the definition of a proved outcome matters more.
