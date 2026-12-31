package identity

// cspell:words adgangskode adgangskodebeskyttelse adgangsnøgler almindelige arkiv beskyttet bruges enkelt filen filer filerne filtype fylder gange hemmeligheder indeholde indeholder læg mappe mapper mapperne navnet nogle peger projektfiler projektmappen symbolsk særlig udpakket uden ugyldigt unikt versionshistorik

import "github.com/devantler-tech/business-site/server/internal/projectcode"

func hostingIntakeProblem(lang string, reason projectcode.IntakeReason) string {
	words := (pageData{Lang: lang}).Words
	switch reason {
	case projectcode.IntakeTooLarge:
		return words("The ZIP is too large. Choose a ZIP that is 50 MB or smaller.",
			"ZIP-filen er for stor. Vælg en på højst 50 MB.")
	case projectcode.IntakeTooManyFiles:
		return words("The ZIP contains too many entries. Include at most 5,000 files and folders in total.",
			"Der er for mange filer og mapper i ZIP-filen. Medtag højst 5.000 i alt.")
	case projectcode.IntakeUnpacksTooLarge:
		return words("The unpacked files exceed 100 MB. Remove some files and create a new ZIP.",
			"Filerne fylder over 100 MB udpakket. Fjern nogle filer, og opret en ny ZIP-fil.")
	case projectcode.IntakeUnreadable:
		return words("We could not read this ZIP. Create a new ZIP and try again.",
			"Vi kunne ikke læse ZIP-filen. Opret en ny ZIP-fil, og prøv igen.")
	case projectcode.IntakeEmpty:
		return words("The ZIP has no project files. Add the files for your project and try again.",
			"ZIP-filen indeholder ingen projektfiler. Tilføj projektets filer, og prøv igen.")
	case projectcode.IntakeLocked:
		return words("The ZIP is password protected. Create a ZIP without password protection.",
			"ZIP-filen er beskyttet med en adgangskode. Opret en ZIP-fil uden adgangskodebeskyttelse.")
	case projectcode.IntakeOutside:
		return words("An entry points outside the project folder. Put every file inside that folder and create a new ZIP.",
			"En fil eller mappe peger uden for projektmappen. Læg alle filer i projektmappen, og opret en ny ZIP-fil.")
	case projectcode.IntakeName:
		return words("A file or folder has an invalid or duplicate name. Give it a simple, unique name and create a new ZIP.",
			"En fil eller mappe har et ugyldigt navn, eller navnet bruges flere gange. Giv den et enkelt, unikt navn, og opret en ny ZIP-fil.")
	case projectcode.IntakeLink:
		return words("The ZIP contains a link or a special file. Include only regular files and folders.",
			"ZIP-filen indeholder et symbolsk link eller en særlig filtype. Medtag kun almindelige filer og mapper.")
	case projectcode.IntakeNested:
		return words("The ZIP contains another archive. Remove it and create a new ZIP.",
			"ZIP-filen indeholder et andet arkiv. Fjern det, og opret en ny ZIP-fil.")
	case projectcode.IntakeHistory:
		return words("The ZIP contains version history. Create a ZIP of your project files without the history folders.",
			"ZIP-filen indeholder versionshistorik. Opret en ZIP-fil med projektets filer uden mapperne med versionshistorik.")
	case projectcode.IntakeKeys:
		return words("Some files may contain passwords, access keys or other secrets. Remove the listed files from the ZIP and try again.",
			"Nogle filer kan indeholde adgangskoder, adgangsnøgler eller andre hemmeligheder. Fjern de viste filer fra ZIP-filen, og prøv igen.")
	default:
		return words("Choose one ZIP file and try again.", "Vælg én ZIP-fil, og prøv igen.")
	}
}
