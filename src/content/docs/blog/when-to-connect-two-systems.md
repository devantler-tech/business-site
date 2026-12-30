---
title: "When to Connect Two Systems, and When to Keep Copying by Hand"
date: 2027-02-23
visibleFrom: "2027-02-23T07:00:00+01:00"
authors:
  - devantler
tags:
  - devantler-tech
  - integrations
  - small-business
description: Do you type the same information into two systems? See when copying by hand is fine, what to try before you pay for an integration, and when one is worth it.
excerpt: Copying between two systems is boring, but not always worth fixing. Here is how to work out when it is.
cover:
  alt: Illustration of two green filing trays joined by a small rail that carries a sheet of paper from one to the other
  image: ../../../assets/editorial/journal-connect-two-systems.webp
---

An order arrives in one system, and somebody types it into another. It takes three minutes. Nobody thinks about it until the day a digit is wrong, or the person who does it is on holiday.

A connection between the two systems can do that work. I build those connections, which are called integrations. I also think you should try two cheaper things first.

## Keep copying by hand when

- **It is only a few times a month.** Then the work is too small to pay anybody to remove it.
- **You decide something each time.** If you read each order and choose what to do with it, the copying isn't the real work.
- **One of the systems will soon be replaced.** Choose the new one first, and ask what it can connect to.
- **The steps still change.** Wait until you have done it the same way for a while.

## Try what already exists

**Look in the settings of both systems.** Many shops, booking systems and accounting systems can already exchange information with the most common others. Search their help pages for the name of your other system.

**Then look for a ready-made connection.** Services such as Zapier and Make connect many well-known systems without any programming. You pay them a subscription, and you look after the setup yourself. For a simple step like "a new order becomes a new row", that is often enough.

If one of them solves it, stop there.

## Work out what it costs you today

Count one ordinary week. How many times do you copy something, and how many minutes does it take, including finding and fixing mistakes?

Half an hour a week is about 22 hours in a year with 45 working weeks. Compare your own number with the price of an integration, and with what else you would use those hours for. If the answer isn't clear, wait.

Time isn't the only cost. An integration can also be worth it when:

1. **A mistake is expensive.** A wrong amount, a missing order or an invoice nobody paid.
2. **It has to happen quickly.** A customer waits until somebody has typed it in.
3. **Only one person can do it.** When that person is away, it stops.
4. **You are growing.** Twice as many orders means twice as much typing.

## An example you can look at

Supplier invoices arrive by email, and they have to end up in the accounts. I built [Bookkeeper](https://github.com/devantler-tech/bookkeeper) for that. It finds the invoices in the mailbox and sends them to Numina, an accounting system.

Moving a file is the easy part. Most of the work was deciding what happens when something goes wrong:

- **What counts as an invoice?** Fixed rules decide, and other mail is left alone.
- **What if a transfer fails?** The next run tries again.
- **What if it misses one?** Numina still reminds you that a receipt is missing.
- **Can it do any damage?** It never moves or deletes a mail.

Ask the same four questions about your own task, whoever builds the connection.

## What an integration asks of you

- **Decisions.** Which system is right when they disagree? What happens to an order that is changed or cancelled later?
- **Access.** Both systems must allow other programs to connect. Some only do that on a more expensive plan, so check it before you order anything.
- **Somebody who notices.** Systems change. A connection that stops should tell you, and somebody must be able to fix it.

So start with one task and one direction: from here to there. Add the next one when the first has run for a while.

[The integrations page](https://devantler.tech/integrations/) describes how I work, and links to the current prices. You get a written proposal with a fixed price before you decide.

## Next step

Tell me how the task works today. Which system should send the information, and which one should receive it? You can also say when you need it ready. The first conversation is free. If a setting or a ready-made connection is enough, I'll say so.

[Describe your workflow](https://devantler.tech/integrations/)
