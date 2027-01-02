// Business descriptions complement the technical catalogue without changing
// its repository set, ranking, licence dispositions or technical routes.
export const clientProducts: Record<string, Record<'en' | 'da', string>> = {
  ksail: { en: 'One tool for setting up and running software environments. Use it yourself, or let your AI assistant do it.', da: 'Ét værktøj til at oprette og drive softwaremiljøer. Brug det selv, eller lad din AI-assistent gøre det.' },
  'world-at-ruin': { en: 'An online fantasy game in early development. A creative project, not a finished game; reuse and hosting are restricted by its licence.', da: 'Et online fantasyspil i tidlig udvikling. Et kreativt projekt, ikke et færdigt spil; licensen begrænser genbrug og hosting.' },
  khoist: { en: 'Tools for describing, combining and publishing reusable data products.', da: 'Værktøjer til at beskrive, kombinere og udgive genbrugelige dataprodukter.' },
  'agent-plugins': { en: 'Installable bundles that give AI coding assistants a consistent way of working.', da: 'Pakker, der giver AI-kodeassistenter en ensartet måde at arbejde på.' },
  'provider-upjet-unifi': { en: 'A reusable connection for managing supported UniFi network equipment through an infrastructure platform.', da: 'En genbrugelig forbindelse til at administrere understøttet UniFi-netværksudstyr via en infrastrukturplatform.' },
  '.github': { en: 'Shared automation for building, checking and releasing software across the portfolio.', da: 'Fælles automatisering til at bygge, kontrollere og udgive software på tværs af porteføljen.' },
  'kyverno-policies': { en: 'Tested rules that help keep application hosting consistent and controlled.', da: 'Testede regler, der hjælper med at holde applikationshosting ensartet og kontrolleret.' },
  'platform-template': { en: 'A reusable starting point for building an application-hosting platform—not a copy of a live installation.', da: 'En genbrugelig startpakke til en platform for applikationshosting, ikke en kopi af en aktiv installation.' },
  'platform-tenant-template': { en: 'A reusable starting point for putting an application on a hosting platform.', da: 'Et genbrugeligt udgangspunkt for at lægge en applikation på en hostingplatform.' }
}

export const agentPluginsSetup = {
  en: {
    description: 'Installable skills, roles and integrations for VS Code, GitHub Copilot CLI, Claude Code and Codex.',
    label: 'Read the installation guide'
  },
  da: {
    description: 'Pakker med færdigheder, roller og integrationer til VS Code, GitHub Copilot CLI, Claude Code og Codex.',
    label: 'Læs installationsvejledningen'
  }
}
