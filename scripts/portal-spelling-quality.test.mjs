// cspell:words fortrydelser sqlerrm
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import test from 'node:test';
import manifest from '../package.json' with { type: 'json' };
import { root, runChecker } from './repository-checks.mjs';

const config = join(root, '.cspell.json');
const glossary = JSON.parse(readFileSync(config, 'utf8'));
const scopedFile = join(root, 'server/internal/webapp/app_test.go');
const calendarFile = join(root, 'server/internal/booking/caldav/busy_test.go');

function runSpellingCheck(args, input) {
  return runChecker('cspell', ['lint', '--config', config,
    '--no-config-search', '--no-progress', '--no-color', '--no-cache', ...args], input);
}

function check(text, file = scopedFile) {
  return runSpellingCheck([`stdin://${file}`], text);
}

function checkFiles(files, options = []) {
  return runSpellingCheck(['--no-glob-symlinks', '--no-follow-symlinks', ...options, ...files]);
}

function assertCompleteScan(result, count) {
  assert.equal(result.status, 0, result.output);
  const summaries = result.output.split(/\r?\n/)
    .filter(line => line.startsWith('CSpell: Files checked:'));
  assert.deepEqual(summaries, [
    `CSpell: Files checked: ${count}, Issues found: 0 in 0 files.`,
  ], 'the checked-file census must equal the complete requested input list');
}

test('the glossary retains default checking and only three exact adversarial URL spellings', () => {
  assert.deepEqual(Object.keys(glossary).sort(), ['language', 'overrides', 'version', 'words']);
  assert.equal(glossary.version, '0.2');
  assert.equal(glossary.language, 'en');
  assert.ok(glossary.words.includes('forespørgsel'));
  assert.ok(glossary.words.includes('pgxpool'));
  for (const fragment of ['fportal', 'fsign', 'ortal']) assert.ok(!glossary.words.includes(fragment));
  assert.deepEqual(glossary.overrides, [{
    filename: 'server/internal/webapp/app_test.go',
    ignoreRegExpList: ['/%70ortal/sign-in', '/portal%2fsign-in', '/%2fportal'],
  }, {
    filename: 'server/internal/booking/caldav/*.go',
    words: ['caldav', 'ical', 'DisableKeepAlives', 'DTEND', 'DTSTAMP', 'DTSTART', 'EXDATE', 'EXRULE',
      'FBTYPE', 'FREEBUSY', 'PRODID', 'RDATE', 'RRULE', 'VCALENDAR', 'VFREEBUSY'],
  }, {
    filename: 'server/internal/{identity/appointment_calendar_{observation.go,observation_test.go,removal.go,removal_test.go,worker.go,worker_test.go},runtimeapp/appointment_calendar{,_test}.go,runtimeapp/stalwart_calendar_check{,_test}.go,runtimeapp/icloud_calendar_check.go}',
    words: ['caldav'],
  }, {
    filename: 'server/internal/booking/combined_busy.go',
    words: ['errgroup'],
  }, {
    filename: 'server/{BOOKINGS.md,internal/booking/caldav/stalwart{,_test}.go}',
    words: ['JMAP'],
  }, {
    filename: 'server/internal/identity/{contact.go,contact_billing_reference_test.go,web/contact.html,web/operator-workspaces.html,web/requests.html}',
    words: ['fakturaoplysninger'],
  }, {
    filename: 'server/internal/identity/{contact.go,contact_billing_reference_test.go,web/contact.html}',
    words: ['nummer', 'postnummer'],
  }, {
    filename: 'server/internal/identity/contact.go',
    words: ['cifre', 'otte', 'virksomhedsnavn'],
  }, {
    filename: 'server/internal/identity/contact_billing_reference_test.go',
    words: ['inputmode'],
  }, {
    filename: 'server/internal/identity/{contact_billing_reference_test.go,web/contact.html}',
    words: ['adressen', 'hente', 'regnskabsprogram'],
  }, {
    filename: 'server/internal/identity/invoice_mail.go',
    words: ['februar', 'juli', 'juni', 'oktober', 'vedhæftet', 'vælge'],
  }, {
    filename: 'server/internal/identity/contact_billing_test.go',
    words: ['Exampleby'],
  }, {
    filename: 'server/internal/identity/{request_list_stage.go,pace_request_test.go,web/triage.html}',
    words: ['Ændringsønske'],
  }, {
    filename: 'server/internal/identity/{pace_review_test.go,web/triage.html}',
    words: ['juridisk', 'vurdering'],
  }, {
    filename: 'server/internal/identity/pace_review{,_test}.go',
    words: ['Vurderingen'],
  }, {
    filename: 'server/internal/identity/web/triage.html',
    words: ['Genoptag', 'hostingprisen', 'mellem', 'milepæle', 'teknologi', 'bilagene', 'krøllede', 'måske', 'parenteser'],
  }, {
    filename: 'server/internal/identity/{project_handoff_test.go,web/triage.html}',
    words: ['delvis'],
  }, {
    filename: 'server/internal/identity/{operator_pace_usage.go,operator_pace_usage_test.go,web/operator-workspaces.html}',
    words: ['forbrug'],
  }, {
    filename: 'server/internal/identity/{operator_pace_usage_test.go,web/operator-workspaces.html}',
    words: ['månedens', 'udgang'],
  }, {
    filename: 'server/internal/identity/web/operator-workspaces.html',
    words: ['Agenttid', 'arbejdstime', 'rettes', 'retter', 'står'],
  }, {
    filename: 'server/internal/identity/web/portal.css',
    words: ['tabular-nums'],
  }, {
    filename: 'server/internal/identity/{offerings.json,web/requests.html,pace_text_test.go,payment_attention_test.go}',
    words: ['andel', 'foran', 'højeste', 'leveringsdato', 'mislykkedes', 'månedens', 'niveau', 'normalt', 'projekter', 'rækkefølgen', 'tilbagebetalingen'],
  }, {
    filename: 'server/internal/identity/offerings.json',
    words: ['aftalen', 'almindelig', 'applikation', 'arbejdsgange', 'beregning', 'beskriver', 'betydning', 'bryder', 'dages', 'databehandling', 'derefter', 'driftsudgifter', 'engangspriser', 'enkelte', 'fejlrettelser', 'forbrug', 'foreslå', 'forpligtelse', 'forventet', 'groft', 'grundpris', 'hostet', 'hostingpris', 'højere', 'koden', 'kortere', 'leveringsdato', 'loven', 'mindst', 'måneders', 'måneds', 'omfanget', 'opkræver', 'oplyser', 'oplyst', 'prioriteringen', 'prioriteten', 'påvirker', 'siger', 'skriftligt', 'stoppe', 'står', 'større', 'størrelser', 'tempoet', 'udgangen', 'udgifter', 'udvikling', 'varsel', 'varslet', 'åbningstider'],
  }, {
    filename: 'server/internal/identity/web/requests.html',
    words: ['Betalingsmåder', 'derefter', 'færre', 'hente', 'midlertidigt', 'modtage', 'omfanget', 'Opgavetype', 'rette', 'Tjek', 'utilgængelig', 'bestille', 'fristen', 'kalenderdag', 'kalenderdage', 'Leveringsfrist', 'Leveringsfristen', 'regnes'],
  }, {
    filename: 'server/internal/identity/{pace_request_test.go,web/requests.html}',
    words: ['arbejder', 'gennemgår', 'ændringsønske', 'ændringsønsker'],
  }, {
    filename: 'server/internal/identity/{pace_release_test.go,web/triage.html}',
    words: ['dyrere', 'Frigiv', 'frigive', 'frigiver', 'Frigivet', 'hverken'],
  }, {
    filename: 'server/internal/identity/{portal_mail.go,proposal_delivery_test.go,web/portal.html,web/triage.html}',
    words: ['leveringsfrist'],
  }, {
    filename: 'server/internal/identity/{operator_offer_agent_test.go,proposal_delivery_test.go,service_quote.go,service_quote_reference_test.go,web/portal.html,web/triage.html}',
    words: ['kalenderdag', 'kalenderdage'],
  }, {
    filename: 'server/internal/runtimeapp/customer_restore_hold{,_test}.go',
    words: ['ciliumnetworkpolicies'],
  }, {
    filename: 'server/DEPENDENCIES.md',
    words: ['configsources', 'eventstream', 'ical', 'rrule', 'sesv', 'teambition'],
  }, {
    filename: 'server/internal/mail/html.go',
    words: ['bgcolor', 'cellspacing', 'Roboto', 'Segoe'],
  }, {
    filename: 'server/internal/mail/html_test.go',
    words: ['afsnit', 'Betingelser', 'trin'],
  }, {
    filename: 'server/internal/mail/ses.go',
    words: ['sesv', 'smithyhttp', 'stscreds'],
  }, {
    filename: 'server/internal/identity/{checkout_service_area_test.go,web/requests.html}',
    words: ['Projekter', 'tilbyder', 'vurdering'],
  }, {
    filename: 'server/internal/identity/web/portal.html',
    words: ['hvilke', 'Indstillingen', 'omfatter', 'opdateringer', 'yderligere'],
  }, {
    filename: 'server/internal/identity/{review_invitation_preferences.go,web/portal.html}',
    words: ['mailindstillinger'],
  }, {
    filename: 'server/internal/identity/{review_invitation_preferences_test.go,web/portal.html}',
    words: ['fravalgt', 'fravælg'],
  }, {
    filename: 'server/internal/identity/{operator_audit_labels.go,web/operator-customers.html}',
    words: ['fravalg'],
  }, {
    filename: 'server/internal/identity/web/operator-customers.html',
    words: ['bedt', 'fravalgt', 'fravælge'],
  }, {
    filename: 'server/internal/identity/{operator_customer_accounts_test.go,web/operator-customers.html}',
    words: ['Kundelisten', 'midlertidigt', 'utilgængelig'],
  }, {
    filename: 'server/internal/identity/{operator_customer_accounts_test.go,operator_directory.go}',
    words: ['kontoens'],
  }, {
    filename: 'server/internal/identity/web/requests.html',
    words: ['afklare', 'engangsydelsen', 'fortsætter', 'listepris', 'lovbestemte', 'lovpligtige', 'omfatter', 'opdateringer', 'opsigelsen', 'opsiger', 'rettigheder', 'ydelserne'],
  }, {
    filename: 'server/internal/identity/web/work-review.html',
    words: ['finansieret'],
  }, {
    filename: 'server/internal/identity/review-invitation-dispatch.sql',
    words: ['hashtextextended'],
  }, {
    filename: 'server/internal/identity/review-invitation-queue.sql',
    words: ['hashtextextended'],
  }, {
    filename: 'server/internal/identity/web/triage.html',
    words: ['dækning', 'engangsydelsen', 'forslag', 'hvilke', 'katalogets', 'konsultation', 'Konsultationsvilkår', 'lovpligtige', 'løses', 'omfatter', 'opdateringer', 'Rediger', 'softwareopdateringer', 'tager', 'Tilpas', 'udfyldt', 'udgangspunkt', 'yderligere'],
  }, {
    filename: 'server/internal/identity/{checkout_guidance_test.go,order_end.go}',
    words: ['enkelt', 'fortsætter', 'hvor', 'midnat', 'opsiger'],
  }, {
    filename: 'server/internal/identity/{billing_end_confirmation.go,client_order_end_test.go}',
    words: ['fortsætter', 'Hjemmesidens', 'listepris', 'opkrævning', 'opsigelse', 'resterende'],
  }, {
    filename: 'server/internal/identity/proposal_update_terms.go',
    words: ['dækket', 'kalenderdag', 'kalenderdage', 'lovpligtige', 'omfatter', 'opdateringer', 'yderligere'],
  }, {
    filename: 'server/internal/identity/proposal_update_terms_test.go',
    words: ['lovpligtige', 'opdateringer'],
  }, {
    filename: 'server/internal/identity/{appointment_booking_page.go,appointment_booking_test.go,appointment_history.go,web/portal.html}',
    words: ['kalenderen', 'kontrollerer', 'ledige', 'reservér', 'reserveres', 'tiden', 'tider', 'tiderne', 'Ugens'],
  }, {
    filename: 'server/internal/identity/{appointment_booking_recovery_test.go,web/portal.html}',
    words: ['ledige', 'tider', 'tjekke'],
  }, {
    filename: 'server/internal/identity/{other_requests_reference_test.go,request_preferences.go,web/requests.html}',
    words: ['administreret', 'engangspriser', 'kapacitet', 'tager', 'vælge'],
  }, {
    filename: 'server/internal/{identity/portal_mail_test.go,webapp/order_terms.go,webapp/order_terms_test.go}',
    words: ['Telefon'],
  }, {
    filename: 'server/internal/identity/{order_terms.go,processing_agreement_test.go,web/requests.html}',
    words: ['Databehandleraftale', 'databehandleraftalen'],
  }, {
    filename: 'server/internal/identity/{operator_audit_labels.go,operator_api_test.go}',
    words: ['aktivitet', 'beskrivelse', 'Gendan', 'invitationsformular', 'kundekonti', 'kundekonto', 'Omdøb', 'revisionshændelser', 'tilgængeligt'],
  }, {
    filename: 'server/internal/identity/operator_audit_search_test.go',
    words: ['Omdøb'],
  }, {
    filename: 'server/internal/identity/{operator_audit_labels.go,operator_audit_search_test.go}',
    words: ['grundlag', 'supportanmodning'],
  }, {
    filename: 'server/internal/identity/{request_revision.go,request_revision_test.go,web/requests.html}',
    words: ['ændringerne', 'Rediger'],
  }, {
    filename: 'server/internal/identity/contact_maintenance_test.go',
    words: ['Rediger'],
  }, {
    filename: 'server/internal/identity/{contact_maintenance_test,proposal_browser_test}.go',
    words: ['tabindex'],
  }, {
    filename: 'server/internal/identity/{operator_audit_labels.go,web/operator.html,web/portal.html}',
    words: ['virksomhedens'],
  }, {
    filename: 'server/internal/identity/operator_audit_labels.go',
    words: ['Forlad'],
  }, {
    filename: 'server/internal/identity/web/portal.html',
    words: ['almindelige', 'ordrer', 'projektkø', 'tilgængeligt'],
  }, {
    filename: 'server/internal/{identity/company_stripe_browser_test.go,stripe/sandbox_test.go,stripe/stripe.go,stripe/customer.go,stripe/checkout_sandbox.go,stripe/checkout_sandbox_test.go}',
    words: ['livemode'],
  }, {
    filename: 'server/internal/identity/runtime_role.go',
    words: ['attnum'],
  }, {
    filename: 'server/internal/identity/web/{portal,requests}.html',
    words: ['penge', 'testbetaling', 'testkort'],
  }, {
    filename: 'server/internal/identity/web/requests.html',
    words: ['foregår', 'testmiljø'],
  }, {
    filename: 'server/internal/identity/{company_workspace_entry_test.go,web/operator.html}',
    words: ['testbetalinger'],
  }, {
    filename: 'server/internal/identity/company_stripe_browser_test.go',
    words: ['testbetaling'],
  }, {
    filename: 'server/internal/identity/{pace_agreement.go,pace_change.go,pace_change_test.go,web/requests.html}',
    words: ['februar', 'fortsætter', 'fortrudt', 'fortrydelsesformular', 'januar', 'juli', 'juni', 'oktober', 'opsigelse', 'startdatoen', 'valg', 'ændring'],
  }, {
    filename: 'server/internal/stripe/pace{,_test}.go',
    words: ['livemode', 'sched'],
  }, {
    filename: 'server/processing-schedules/*.da.txt',
    words: [
      'adgangsnøgler', 'ansatte', 'administratorer', 'afsenderens', 'appen', 'appens', 'artikel',
      'behandler', 'behandlingsbilag', 'besked', 'besøgende', 'bookingappen', 'bookinger', 'brugerne',
      'brugerroller', 'bygning', 'certificeret', 'daglig', 'dataansvarlig', 'databasen', 'databehandler',
      'databeskyttelsesforordningens', 'domæne', 'foran', 'foranstaltninger', 'forbinder', 'frisør',
      'globalt', 'hashet', 'hemmeligheder', 'henvisninger', 'hjælper', 'hoste', 'hvem', 'indtaster', 'irland', 'kontaktformularen', 'kopi', 'leverandører',
      'ligge', 'logfiler', 'loginoplysninger', 'loglageret', 'løber', 'mellem', 'navne', 'netværk', 'numre', 'offentliggør', 'omtrentlig', 'ophør',
      'ophøret', 'ordrelinjer', 'personer', 'punkt', 'påmindelser', 'roteres', 'salonen', 'salonens', 'samt',
      'servere', 'serverne', 'servicen', 'servicens', 'sidens', 'sikkerhed', 'skriftlig', 'skriver', 'slettet',
      'standardkontraktbestemmelser', 'statistik', 'systemerne', 'tekniske', 'tjeneste', 'totrinslogin', 'tyskland', 'udgående', 'udlevering',
      'udleveret', 'underdatabehandlere', 'undtagen', 'vedligeholde', 'vegne', 'vokser', 'webappen', 'webservicen',
    ],
  }, {
    filename: 'server/processing-schedules/sample-web-app.{en,da}.txt',
    words: ['Eksempelvej', 'Klip', 'klipogkroller', 'Krøller'],
  }, {
    filename: 'server/processing-schedules/*.txt',
    words: ['EMEA', 'SARL'],
  }, {
    filename: 'server/internal/identity/project_ending_test.go',
    words: ['Koden', 'hentes'],
  }, {
    filename: 'server/internal/identity/web/requests.html',
    words: ['lukker', 'vist'],
  }, {
    filename: 'server/internal/identity/web/triage.html',
    words: ['opsigelsen', 'lukker', 'overtagelsen'],
  }, {
    filename: 'server/internal/identity/{project_content_inventory_template_test,hosted_domain_test,work_review_render_test}.go',
    words: ['tabindex'],
  }, {
    filename: 'server/internal/identity/operator_project.go',
    words: ['overtagelsen', 'svaret', 'rediger'],
  }, {
    filename: 'server/internal/identity/project_closeout_test.go',
    words: ['delvis'],
  }, {
    filename: 'server/internal/identity/portal_menu_test.go',
    words: ['hjem', 'projekter', 'møder'],
  }, {
    filename: 'server/internal/identity/web/operator.html',
    words: ['møder', 'projekter'],
  }, {
    filename: 'server/internal/identity/web/portal.html',
    words: ['hjem', 'møder', 'projekter'],
  }, {
    filename: 'server/internal/identity/operator_overview.go',
    words: ['leveringsfrist', 'overskredet', 'leveres', 'snart', 'leveringen', 'mailen', 'adressen', 'frem', 'fakturaen', 'forbered', 'leveringsdato', 'svarer', 'tjekket', 'koden', 'hente', 'registreres', 'applikation', 'tilføj', 'mangler', 'udkast', 'nede', 'nylig', 'tjekkes', 'tilbagebetalingen', 'fristen', 'tilbagebetaling', 'leveringsfristen', 'applikationer', 'virksomhedens', 'problemer', 'besked', 'projekter'],
  }, {
    filename: 'server/internal/identity/operator_overview_tasks_test.go',
    words: ['fakturaen', 'mailen', 'kom', 'frem', 'forbered', 'besked'],
  }, {
    filename: 'server/CONTACT-MAINTENANCE.md',
    words: ['projekter'],
  }, {
    filename: 'server/internal/identity/client_home_test.go',
    words: ['projekter'],
  }, {
    filename: 'server/internal/identity/customer_home_actions_test.go',
    words: ['projekter'],
  }, {
    filename: 'server/internal/identity/customer_projects_test.go',
    words: ['hjemmeside', 'ændring', 'projekter', 'tabindex'],
  }, {
    filename: 'server/internal/identity/pace_request_test.go',
    words: ['ændring'],
  }, {
    filename: 'server/internal/identity/agent_activity.go',
    words: ['agenten', 'beskeden', 'bestillingen', 'datoen', 'detaljerne', 'ellers', 'flytter', 'forkert', 'fortsætte', 'genoptage', 'hentes', 'koden', 'kopi', 'levér', 'lukke', 'lykkes', 'nede', 'penge', 'spørge', 'spørgsmålet', 'stoppe', 'tjekket', 'vente', 'åbent'],
  }, {
    filename: 'server/internal/identity/agent_activity_test.go',
    words: ['agenten', 'agenterne', 'arbejder', 'foreslår', 'forløb', 'lovgivning'],
  }, {
    filename: 'server/internal/identity/agent_history.go',
    words: ['agenten', 'begyndte', 'fulgte', 'holdt', 'meldte', 'mislykkedes', 'ophævede', 'sagde', 'satte', 'spurgte', 'spørgsmålet', 'stoppede', 'svarede', 'tjekket', 'udgivet', 'ændrede'],
  }, {
    filename: 'server/internal/identity/agent_history_regression_test.go',
    words: ['projekter'],
  }, {
    filename: 'server/internal/identity/agent_history_test.go',
    words: ['lovgivning'],
  }, {
    filename: 'server/internal/identity/agent_integration_test.go',
    words: ['beskeden', 'hvem', 'lykkes', 'menuen', 'tjekket', 'unreviewed'],
  }, {
    filename: 'server/internal/identity/agent_mail.go',
    words: ['fortsætte', 'gange', 'svaret'],
  }, {
    filename: 'server/internal/identity/agent_mail_daily.go',
    words: ['adgange', 'fortrydelser', 'frister', 'hjemmesider', 'materiale', 'meldte', 'opsigelser', 'overblik', 'problemer', 'projekter'],
  }, {
    filename: 'server/internal/identity/agent_mail_test.go',
    words: ['adgange', 'fortrydelser', 'opsigelser', 'overblik'],
  }, {
    filename: 'server/internal/identity/web/agent-activity.html',
    words: ['agenten', 'agenterne', 'arbejder', 'derefter', 'foreslår', 'forløb', 'forsinket', 'forslag', 'fortsætte', 'orden', 'projekter', 'siger', 'trin', 'vurdering'],
  }, {
    filename: 'server/internal/identity/web/requests.html',
    words: ['hvem', 'står'],
  }, {
    filename: 'server/internal/identity/web/triage.html',
    words: ['forløb'],
  }, {
    filename: 'server/internal/identity/work-pauses.sql',
    words: ['sqlerrm'],
  }, {
    filename: 'server/internal/identity/workspace_request_test.go',
    words: ['projekter'],
  }, {
    filename: 'server/internal/identity/testdata/managed-dns-route53-policy.json',
    words: ['hostedzone'],
  }]);
});

test('processing schedule wording is scoped to the schedules and typos remain visible', () => {
  const danish = join(root, 'server/processing-schedules/website.da.txt');
  const english = join(root, 'server/processing-schedules/website.en.txt');
  const sample = join(root, 'server/processing-schedules/sample-web-app.en.txt');
  const triage = join(root, 'server/internal/identity/web/triage.html');
  for (const [text, file] of [
    ['Underdatabehandlere og standardkontraktbestemmelser', danish],
    ['Henvisninger, omtrentlig placering og statistik', danish],
    ['Amazon Web Services EMEA SARL', english],
    ['Salon Klip og Krøller ApS, Eksempelvej 100, klipogkroller', sample],
    ['felter i krøllede parenteser; bilagene', triage],
  ]) {
    const valid = check(text, file);
    assert.equal(valid.status, 0, valid.output);
  }
  for (const [word, file] of [
    ['underdatabehandlere', scopedFile], ['underdatabehandllere', danish], ['Klip', english],
    ['henvisningger', danish], ['omtrentlig', scopedFile],
    ['SARL', scopedFile], ['krøllede', scopedFile], ['parentesser', triage],
  ]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('Danish monthly cancellation wording is scoped and spelling errors still fail', () => {
  const notice = join(root, 'server/internal/identity/order_end.go');
  const valid = check('opsiger ved midnat', notice);
  assert.equal(valid.status, 0, valid.output);
  const review = join(root, 'server/internal/identity/billing_end_confirmation.go');
  const reviewCopy = check('opsigelse ved næste opkrævning', review);
  assert.equal(reviewCopy.status, 0, reviewCopy.output);
  for (const [word, file] of [
    ['midnat', scopedFile], ['opsigerr', notice], ['opkrævning', scopedFile], ['opsigelsee', review],
  ]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('the Danish agreement phone label is scoped and still spellchecked', () => {
  const terms = join(root, 'server/internal/webapp/order_terms.go');
  const valid = check('Telefon', terms);
  assert.equal(valid.status, 0, valid.output);
  for (const [word, file] of [['Telefon', scopedFile], ['Teelefon', terms]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('standalone software update wording is scoped and spelling errors still fail', () => {
  const checkout = join(root, 'server/internal/identity/web/requests.html');
  const valid = check('lovpligtige opdateringer', checkout);
  assert.equal(valid.status, 0, valid.output);
  for (const [word, file] of [['lovpligtige', scopedFile], ['lovpligtge', checkout]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('Danish Pace usage labels are scoped and still spellchecked', () => {
  const usage = join(root, 'server/internal/identity/web/operator-workspaces.html');
  const usageTest = join(root, 'server/internal/identity/operator_pace_usage_test.go');
  const valid = check('Agenttid og forbrug ved månedens udgang', usage);
  assert.equal(valid.status, 0, valid.output);
  const testCopy = check('Åbne ved månedens udgang', usageTest);
  assert.equal(testCopy.status, 0, testCopy.output);
  for (const [word, file] of [['Agenttid', scopedFile], ['månedens udgang', scopedFile], ['forbrugg', usage], ['udganng', usage]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('the CSS numeric alignment keyword is scoped and still spellchecked', () => {
  const styles = join(root, 'server/internal/identity/web/portal.css');
  const valid = check('font-variant-numeric: tabular-nums;', styles);
  assert.equal(valid.status, 0, valid.output);
  for (const [word, file] of [['tabular-nums', scopedFile], ['tabular-nusm', styles]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('Danish offer terms stay scoped to the catalogue and its typos remain visible', () => {
  const catalogue = join(root, 'server/internal/identity/offerings.json');
  const terms = check('fejlrettelser og databehandling. Der er ingen fast leveringsdato.', catalogue);
  assert.equal(terms.status, 0, terms.output);
  for (const [word, file] of [['databehandling', scopedFile], ['leveringsdato', scopedFile], ['databehandlng', catalogue], ['levringsdato', catalogue]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('calendar protocol terms are accepted in the adapter and typos remain visible', () => {
  const protocol = check('package caldav\n// VFREEBUSY has a DTSTART and a DTEND. DisableKeepAlives is set.', calendarFile);
  assert.equal(protocol.status, 0, protocol.output);
  const removal = check('caldav', join(root, 'server/internal/identity/appointment_calendar_removal.go'));
  assert.equal(removal.status, 0, removal.output);
  const runtime = join(root, 'server/internal/runtimeapp/appointment_calendar_test.go');
  const aggregation = join(root, 'server/internal/booking/combined_busy.go');
  const selectedHost = check('caldav', runtime);
  assert.equal(selectedHost.status, 0, selectedHost.output);
  const iCloudVerifier = check('caldav', join(root, 'server/internal/runtimeapp/icloud_calendar_check.go'));
  assert.equal(iCloudVerifier.status, 0, iCloudVerifier.output);
  const dependency = check('errgroup', aggregation);
  assert.equal(dependency.status, 0, dependency.output);
  for (const [word, file] of [['caldav', scopedFile], ['VFREEBUSY', scopedFile], ['VFREEBYSU', calendarFile],
    ['errgroup', scopedFile], ['errgruop', aggregation]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('dependency names are accepted only in their inventory', () => {
  const inventory = join(root, 'server/DEPENDENCIES.md');
  const names = check([
    'github.com/emersion/go-ical', 'github.com/teambition/rrule-go',
    'github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream',
    'github.com/aws/aws-sdk-go-v2/internal/configsources',
  ].join(' '), inventory);
  assert.equal(names.status, 0, names.output);
  for (const [word, file] of [
    ['teambition', scopedFile], ['teambitoin', inventory],
    ['eventstream configsources', scopedFile], ['eventstrem configsoures', inventory],
  ]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('the pinned checker examines the complete tracked server source', () => {
  const version = spawnSync('cspell', ['--version'], { encoding: 'utf8', timeout: 30000 });
  assert.ifError(version.error);
  assert.equal(version.status, 0);
  assert.equal(version.stdout.trim(), manifest.devDependencies.cspell);
  const tracked = spawnSync('git', ['ls-files', '-z', '--', 'server'], {
    cwd: root, encoding: 'utf8', timeout: 30000,
  });
  assert.ifError(tracked.error);
  assert.equal(tracked.status, 0);
  const files = tracked.stdout.split('\0').filter(file => /\.(go|html|m?js|css|md|sql|json|txt)$/.test(file));
  assert.ok(files.length > 0);
  assertCompleteScan(checkFiles(files), files.length);
});

test('the complete-scan census accepts two actual checked files', () => {
  // Stay in the same selection scope as the tracked source and resolve host aliases.
  const directory = realpathSync(mkdtempSync(join(root, 'portal-spelling-census-')));
  try {
    const files = ['first.txt', 'second.txt'].map(name => join(directory, name));
    for (const file of files) writeFileSync(file, 'Authentication confirmed.');
    assertCompleteScan(checkFiles(files), files.length);
  } finally {
    rmSync(directory, { recursive: true });
  }
});

for (const omission of ['symlink', 'excluded']) {
  test(`the complete-scan census rejects a silently ${omission} input beside a checked file`, () => {
    const directory = realpathSync(mkdtempSync(join(root, 'portal-spelling-census-')));
    try {
      const ordinary = join(directory, 'ordinary.txt');
      const typo = join(directory, 'typo.txt');
      const linked = join(directory, 'linked.txt');
      writeFileSync(ordinary, 'Authentication confirmed.');
      writeFileSync(typo, 'authentciation');
      symlinkSync(typo, linked);
      const files = [ordinary, omission === 'symlink' ? linked : typo];
      const result = checkFiles(files, omission === 'excluded' ? ['--exclude', relative(root, typo)] : []);
      assert.equal(result.status, 0, result.output);
      assert.match(result.output, /Files checked: 1, Issues found: 0 in 0 files\./);
      assert.throws(() => assertCompleteScan(result, files.length), /checked-file census/);
    } finally {
      rmSync(directory, { recursive: true });
    }
  });
}

test('valid Danish copy and project API names pass the real checker', () => {
  const result = check('Send forespørgsel. Dine projektforespørgsler. Andre opgaver vurderer tidsplan. pgxpool openfeature PKCE. contacttrial contacttrialintegration contactintegration autofocus. pipefail coverprofile.');
  assert.equal(result.status, 0, result.output);
});

test('checkout wording is scoped to the request template and typos remain visible', () => {
  const template = join(root, 'server/internal/identity/web/requests.html');
  const wording = check('Betalingsmåder midlertidigt utilgængelig', template);
  assert.equal(wording.status, 0, wording.output);
  for (const [word, file] of [['midlertidigt', scopedFile], ['utilgænglig', template]]) {
    const result = check(word, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  }
});

test('only the three exact encoded paths pass in their actual refusal fixture', () => {
  const result = check('"/%70ortal/sign-in" "/portal%2fsign-in" "/%2fportal"');
  assert.equal(result.status, 0, result.output);
});

for (const [name, text, file] of [
  ['English typo beside the URL fixture', 'authentciation', scopedFile],
  ['Danish typo beside the URL fixture', 'forespøgrsler', scopedFile],
  ['host package typo', 'contacttrialhosst', scopedFile],
  ['timing package typo', 'contaccttrial', scopedFile],
  ['contact build-tag typo', 'contactintegraton', scopedFile],
  ['pipeline option typo', 'pipefial', scopedFile],
  ['coverage option typo', 'coverprofille', scopedFile],
  ['native file API typo', 'Nlnk', scopedFile],
  ['schema compiler typo', 'protocc', scopedFile],
  ['unrelated bare fragments', 'fportal fsign ortal', scopedFile],
  ['same URL outside the one scoped fixture', '"/%2fportal"', join(root, 'server/internal/runtimeapp/config_test.go')],
]) {
  test(`${name} remains a real spelling failure`, () => {
    const result = check(text, file);
    assert.equal(result.status, 1, result.output);
    assert.match(result.output, /Unknown word/);
  });
}

test('checkout service-area words are local and typos still fail', () => {
  const template = join(root, 'server/internal/identity/web/requests.html');
  const fixture = join(root, 'server/internal/identity/checkout_service_area_test.go');
  for (const file of [template, fixture]) {
    const valid = check('Projekter kræver en vurdering.', file);
    assert.equal(valid.status, 0, valid.output);
  }
  for (const [word, file] of [['vurderign', template], ['vurdering', scopedFile]]) {
    const invalid = check(word, file);
    assert.equal(invalid.status, 1, invalid.output);
    assert.match(invalid.output, /Unknown word/);
  }
});
