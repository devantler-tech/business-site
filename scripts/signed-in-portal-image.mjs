const repository = "ghcr.io/devantler-tech/business-site";

export function resolvePortalImage(args) {
  const [first, digest] = args;
  if (args.length === 1 && /^\d+\.\d+\.\d+$/.test(first)) {
    return { image: `${repository}:${first}`, label: first };
  }
  if (args.length === 2 && first === "--candidate-digest" && /^sha256:[0-9a-f]{64}$/.test(digest)) {
    return { image: `${repository}@${digest}`, label: `candidate ${digest}` };
  }
  throw new Error("Name one portal version or use --candidate-digest sha256:<64 lowercase hex characters>.");
}
