---
title: "What Does It Cost to Connect a System to e-conomic or Dinero?"
date: 2027-03-02
visibleFrom: "2027-03-02T07:00:00+01:00"
authors:
  - devantler
tags:
  - devantler-tech
  - integrations
  - small-business
description: See when a ready-made app is enough, which e-conomic or Dinero plan you need for a connection, and what makes the price of an integration go up or down.
excerpt: Check for a ready-made app and look at your plan first. Then you know what you need a price for.
cover:
  alt: Illustration of an open green ledger with a cable that runs to a small shop counter with a till
  image: ../../../assets/editorial/journal-accounting-connection.webp
---

Orders, bookings or hours are in one system, and the accounts are in e-conomic or Dinero. You would like to stop typing the same numbers twice. What does that cost?

It depends on whether somebody has already made the connection you need. So start there.

## First: is there an app already?

Both systems have a list of apps and integrations made by others. Look for the name of your shop, booking or time system in [e-conomic's list](https://www.e-conomic.dk/apps-og-udvidelser) or [Dinero's list](https://dinero.dk/integrationer/).

If it is there, try that one before you ask anybody to build something. You usually pay a monthly amount, and the supplier looks after it. Check three things during the trial:

- Does it move what you need, also refunds and credit notes?
- Does VAT end up in the right place? Try a sale abroad too, if you have any.
- What does it cost with the number of orders you have in a busy month?

If it does the job, you are done.

## Then: does your plan allow it?

A connection needs access to your accounts, and the cheapest plans don't give it. This is how it was in December 2026:

- **e-conomic:** apps that create invoices or entries need [Plus or a larger plan](https://www.e-conomic.dk/support/artikler/priser-og-pakker-i-e-conomic-ny). On Basis, apps can only read, apart from payroll and year-end tools.
- **Dinero:** you need [Pro or Total](https://developer.dinero.dk/documentation/personal-integration/), and Dinero has to approve the request for access.

If you have to move to a larger plan, count the difference as part of the price. You pay it every month.

## What moves the price

Two connections to the same accounting system can be very different pieces of work. These questions decide most of it:

1. **One direction or two?** Sending orders to the accounts is simpler than also sending payments back to the shop.
2. **How many kinds of things?** An invoice is one. Customers, products, credit notes and fees each add work.
3. **How different is the VAT?** Danish sales with one rate are simple. Sales to other countries, or goods without VAT, need rules that your accountant should agree to.
4. **Draft or booked?** A draft that you approve is safer and simpler to begin with. When it books by itself, a mistake is harder to undo.
5. **What happens when something fails?** The connection has to try again without making the same invoice twice, and tell somebody when it can't.

The last one is easy to forget when you compare offers. Ask what happens if the accounting system is down for an hour.

## Compare offers on the same things

Ask each supplier for this in writing:

- the price to build it, and exactly what it covers
- the price per month afterwards, and who fixes it when one of the systems changes
- what a change costs later
- how you can try it before it touches your real accounts
- what you keep if you change supplier

Then compare it with [what typing by hand costs you today](https://devantler.tech/blog/when-to-connect-two-systems/). A few invoices a month are rarely worth an integration.

## What I have built myself

My own two connections go to Numina, another Danish accounting system. One sends supplier invoices from a mailbox. The other turns payments from Stripe into drafts with VAT and fees. I haven't built one for e-conomic or Dinero yet, and I'd say so in a proposal too.

The questions above come from that work. The code is public in [Bookkeeper](https://github.com/devantler-tech/bookkeeper), so you or somebody you trust can look at it.

## Next step

Write down which system the information comes from, what should end up in the accounts, and how many there are in a normal month. Tell me which plan you have as well.

The first conversation is free. If a ready-made app is enough, I'll say so. If not, you get a written proposal with a fixed price before you decide.

[See how I work and find the current prices](https://devantler.tech/integrations/)
