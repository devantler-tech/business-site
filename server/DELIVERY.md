# Deliver a website

## 5. Let the customer try it before launch

Read the [public safeguards](WEBSITE-ADDONS.md#delivery-safeguards) and the private handbook at `customers/delivering-a-website.md` with these commands.

```sh
gh api repos/devantler-tech/handbook/contents/README.md -H 'Accept: application/vnd.github.raw'
gh api repos/devantler-tech/handbook/contents/customers/delivering-a-website.md -H 'Accept: application/vnd.github.raw'
gh api repos/devantler-tech/handbook/contents/customers/offer-and-support.md -H 'Accept: application/vnd.github.raw'
gh api repos/devantler-tech/handbook/contents/customers/portal-operations.md -H 'Accept: application/vnd.github.raw'
```

If any read fails, is incomplete or comes back empty, the rules still apply and you may only fix breakage and finish your own open pull requests.
Report this in the run report and do no new work, client work, sales, publishing or spending.
