---
title: Hvornår skal du forbinde to systemer, og hvornår er det fint at taste selv?
description: Taster du de samme oplysninger ind i to systemer? Se, hvornår det er fint at blive ved, hvad du kan prøve først, og hvornår en integration er pengene værd.
coverAlt: Illustration af to grønne brevbakker, der er forbundet af en lille skinne, som fører et ark papir fra den ene til den anden
---

En ordre lander i ét system, og nogen taster den ind i et andet. Det tager tre minutter. Ingen tænker over det, før et ciffer er forkert, eller den, der plejer at gøre det, er på ferie.

En forbindelse mellem de to systemer kan gøre arbejdet. Jeg bygger den slags forbindelser, som kaldes integrationer. Jeg synes også, at du skal prøve to billigere ting først.

## Bliv ved med at taste selv, når

- **Det kun sker få gange om måneden.** Så er arbejdet for lille til at betale nogen for at fjerne det.
- **Du tager stilling hver gang.** Hvis du læser hver ordre og vælger, hvad der skal ske med den, er det ikke indtastningen, der er det egentlige arbejde.
- **Et af systemerne snart skal skiftes ud.** Vælg det nye først, og spørg, hvad det kan forbindes med.
- **I stadig laver om på, hvordan I gør.** Vent, til I har gjort det på samme måde et stykke tid.

## Prøv det, der allerede findes

**Kig i indstillingerne i begge systemer.** Mange webshops, bookingsystemer og regnskabssystemer kan allerede udveksle oplysninger med de mest almindelige af de andre. Søg efter navnet på dit andet system på deres hjælpesider.

**Kig så efter en færdig forbindelse.** Tjenester som Zapier og Make forbinder mange kendte systemer, uden at nogen skal programmere. Du betaler et abonnement og passer selv opsætningen. Til et enkelt trin som "en ny ordre bliver til en ny række" er det ofte nok.

Løser en af dem problemet, så stop der.

## Regn ud, hvad det koster dig i dag

Tæl i en almindelig uge. Hvor mange gange flytter du oplysninger fra det ene system til det andet, og hvor mange minutter tager det, når du også regner med at finde og rette fejl?

En halv time om ugen er omkring 22 timer på et år med 45 arbejdsuger. Sammenlign dit eget tal med prisen på en integration og med, hvad du ellers ville bruge timerne på. Er svaret ikke tydeligt, så vent.

Tid er ikke det eneste, det koster. En integration kan også være det værd, når:

1. **En fejl er dyr.** Et forkert beløb, en ordre, der mangler, eller en faktura, ingen fik betalt.
2. **Det skal gå hurtigt.** En kunde venter, til nogen har tastet det ind.
3. **Kun én person kan gøre det.** Når den person er væk, går det i stå.
4. **I vokser.** Dobbelt så mange ordrer er dobbelt så meget at taste.

## Et eksempel, du kan se nærmere på

Fakturaer fra leverandører kommer på mail, og de skal ende i regnskabet. Det har jeg bygget [Bookkeeper](https://github.com/devantler-tech/bookkeeper) til. Den finder fakturaerne i mailboksen og sender dem til regnskabssystemet Numina.

Det er nemt at flytte en fil. Det meste af arbejdet var at beslutte, hvad der skal ske, når noget går galt:

- **Hvad er en faktura?** Det afgør faste regler, og anden mail bliver ladt i fred.
- **Hvad hvis en overførsel mislykkes?** Næste kørsel prøver igen.
- **Hvad hvis den overser en?** Numina minder dig stadig om, at der mangler et bilag.
- **Kan den gøre skade?** Den flytter eller sletter aldrig en mail.

Stil de samme fire spørgsmål om din egen opgave, uanset hvem der bygger forbindelsen.

## Det kræver en integration af dig

- **Beslutninger.** Hvilket system har ret, når de er uenige? Hvad sker der med en ordre, som senere bliver ændret eller annulleret?
- **Adgang.** Begge systemer skal give andre programmer lov til at koble sig på. Nogle gør det kun på et dyrere abonnement, så undersøg det, før du bestiller noget.
- **En, der holder øje.** Systemer ændrer sig. En forbindelse, der går i stå, skal sige til, og nogen skal kunne rette den.

Så begynd med én opgave og én retning: herfra og dertil. Tag den næste, når den første har kørt et stykke tid.

På [siden om integrationer](https://devantler.tech/da/integrations/) kan du se, hvordan jeg arbejder, og finde de aktuelle priser. Du får et skriftligt tilbud med en fast pris, før du beslutter dig.

## Næste skridt

Skriv, hvordan arbejdet foregår i dag, og hvilke systemer der skal sende og modtage oplysningerne. Du kan også skrive, hvornår det skal være klar. Den første samtale er gratis. Hvis en indstilling eller en færdig forbindelse er nok, siger jeg det.

[Beskriv din arbejdsgang](https://devantler.tech/da/integrations/)
