import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { deliver, openAccounts } from '../../src/components/business/integration-example.js'

type Step = [step: string, attempt: number]

/** Send order 1041 to accounts that first answer the given attempt. */
async function send (answered: number): Promise<{ booked: string[], steps: Step[] }> {
  const booked: string[] = []
  const steps: Step[] = []
  await deliver({ number: '1041', total: 240 }, {
    receive: openAccounts((order: { number: string }) => { booked.push(order.number) }),
    answers: (attempt: number) => attempt >= answered,
    tell: (step: string, attempt: number) => { steps.push([step, attempt]) },
    pause: async () => { await Promise.resolve() }
  })
  return { booked, steps }
}

void test('an ordinary order is booked at once', async () => {
  assert.deepEqual(await send(1), { booked: ['1041'], steps: [['sending', 1], ['done', 1]] })
})

void test('an order waits while the accounts are down and arrives once', async () => {
  assert.deepEqual(await send(2), {
    booked: ['1041'],
    steps: [['sending', 1], ['waiting', 1], ['sending', 2], ['done', 2]]
  })
})

void test('the same order twice gives one booking', () => {
  const booked: string[] = []
  const receive = openAccounts((order: { number: string }) => { booked.push(order.number) })
  for (const number of ['1041', '1041', '1042']) receive({ number })
  assert.deepEqual(booked, ['1041', '1042'])
})

void test('the example has no way to send or save anything', () => {
  const source = readFileSync(new URL('../../src/components/business/integration-example.js', import.meta.url), 'utf8')
  assert.doesNotMatch(source, /fetch|XMLHttpRequest|sendBeacon|WebSocket|EventSource|import\b|localStorage|sessionStorage|cookie|indexedDB|\.src\b|\.href\b/)
})
