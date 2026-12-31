package identity

// cspell:words fandt

type proposalDeclineOption struct {
	Value   string
	English string
	Danish  string
}

var proposalDeclineOptions = [...]proposalDeclineOption{
	{Value: "price", English: "The price is too high", Danish: "Prisen er for høj"},
	{Value: "fit", English: "It isn't what I need", Danish: "Det er ikke det, jeg har brug for"},
	{Value: "timing", English: "It takes too long", Danish: "Det tager for lang tid"},
	{Value: "alternative", English: "I found another solution", Danish: "Jeg fandt en anden løsning"},
	{Value: "other", English: "Something else", Danish: "Noget andet"},
}

func findProposalDeclineOption(reason string) (proposalDeclineOption, bool) {
	for _, option := range proposalDeclineOptions {
		if option.Value == reason {
			return option, true
		}
	}
	return proposalDeclineOption{}, false
}

func validProposalDeclineReason(reason string) bool {
	_, known := findProposalDeclineOption(reason)
	return reason == "" || known
}

func (o proposalDeclineOption) Label(lang string) string {
	return auditLabel(lang, o.English, o.Danish)
}

func (requestPageData) DeclineReasonOptions() [5]proposalDeclineOption {
	return proposalDeclineOptions
}
