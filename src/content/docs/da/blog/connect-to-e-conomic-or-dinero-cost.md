---
title: Hvad koster det at forbinde et system til e-conomic eller Dinero?
description: Se, hvornår en færdig app er nok, hvilken pakke i e-conomic eller Dinero du skal have, og hvad der gør en integration dyrere eller billigere.
coverAlt: Illustration af en åben grøn regnskabsbog med et kabel, der løber hen til en lille butiksdisk med et kasseapparat
---

Ordrer, bookinger eller timer ligger i ét system, og regnskabet ligger i e-conomic eller Dinero. Du vil gerne slippe for at taste de samme tal to gange. Hvad koster det?

Det afhænger af, om nogen allerede har lavet den forbindelse, du mangler. Så begynd der.

## Først: Findes der en app?

Begge systemer har en liste over apps og integrationer, som andre har lavet. Søg efter navnet på din webshop, dit bookingsystem eller dit timesystem på [e-conomics liste](https://www.e-conomic.dk/apps-og-udvidelser) eller [Dineros liste](https://dinero.dk/integrationer/).

Findes den, så prøv den, før du beder nogen om at bygge noget. Du betaler som regel et fast beløb om måneden, og leverandøren passer den. Undersøg tre ting i prøveperioden:

- Flytter den det, du har brug for, også refusioner og kreditnotaer?
- Lander momsen det rigtige sted? Prøv også et salg til udlandet, hvis du har den slags.
- Hvad koster den med det antal ordrer, du har i en travl måned?

Løser den opgaven, er du færdig.

## Så: Giver din pakke lov til det?

En forbindelse skal have adgang til dit regnskab, og det får den ikke på de billigste pakker. Sådan var det i december 2026:

- **e-conomic:** Apps, der opretter fakturaer eller posteringer, kræver [Plus eller en større pakke](https://www.e-conomic.dk/support/artikler/priser-og-pakker-i-e-conomic-ny). På Basis kan apps kun læse, bortset fra løn- og årsafslutningsprogrammer.
- **Dinero:** Du skal have [Pro eller Total](https://developer.dinero.dk/documentation/personal-integration/), og Dinero skal godkende, at du får adgang.

Skal du op på en større pakke, så regn forskellen med i prisen. Den betaler du hver måned.

## Det afgør prisen

To forbindelser til det samme regnskabssystem kan være vidt forskellige opgaver. Disse spørgsmål afgør det meste:

1. **Én vej eller begge veje?** Det er enklere kun at sende ordrer til regnskabet end også at sende betalinger tilbage til webshoppen.
2. **Hvor mange slags oplysninger?** En faktura er én. Kunder, varer, kreditnotaer og gebyrer giver hver især mere arbejde.
3. **Hvor forskellig er momsen?** Dansk salg med én sats er enkelt. Salg til andre lande eller varer uden moms kræver regler, som din revisor eller bogholder bør sige god for.
4. **Kladde eller bogført?** En kladde, du selv godkender, er både sikrere og enklere at begynde med. Bogfører den selv, er en fejl sværere at rette.
5. **Hvad sker der, når noget går galt?** Forbindelsen skal prøve igen uden at lave den samme faktura to gange, og den skal sige til, når det ikke lykkes.

Det sidste er let at glemme, når du sammenligner tilbud. Spørg, hvad der sker, hvis regnskabssystemet er nede i en time.

## Sammenlign tilbud på de samme ting

Bed hver leverandør om at få dette på skrift:

- hvad det koster at bygge, og præcis hvad prisen dækker
- hvad det koster om måneden bagefter, og hvem der retter den, når et af systemerne ændrer sig
- hvad en ændring koster senere
- hvordan du kan prøve den, før den rører dit rigtige regnskab
- hvad du beholder, hvis du skifter leverandør

Sammenlign det så med, [hvad det koster dig at taste selv](https://devantler.tech/da/blog/when-to-connect-two-systems/). Få fakturaer om måneden er sjældent nok til, at en integration betaler sig.

## Det har jeg selv bygget

Mine egne to forbindelser går til Numina, som også er et dansk regnskabssystem. Den ene sender leverandørfakturaer fra mailen. Den anden gør betalinger fra Stripe til kladder med moms og gebyrer. Jeg har ikke bygget en til e-conomic eller Dinero endnu, og det vil jeg også skrive i et tilbud.

Spørgsmålene ovenfor kommer fra det arbejde. Koden ligger åbent i [Bookkeeper](https://github.com/devantler-tech/bookkeeper), så du eller en, du stoler på, kan se den igennem.

## Næste skridt

Skriv ned, hvilket system oplysningerne kommer fra, hvad der skal ende i regnskabet, og hvor mange der er på en almindelig måned. Skriv også, hvilken pakke du har.

Den første samtale er gratis. Er en færdig app nok, siger jeg det. Er den ikke, får du et skriftligt tilbud med en fast pris, før du beslutter dig.

[Se, hvordan jeg arbejder, og find de aktuelle priser](https://devantler.tech/da/integrations/)
