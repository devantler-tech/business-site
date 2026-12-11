CREATE TABLE public.portal_review_invitation_opt_outs (
  issuer text NOT NULL,
  subject text NOT NULL,
  PRIMARY KEY (issuer, subject)
);

REVOKE ALL ON public.portal_review_invitation_opt_outs FROM PUBLIC;

CREATE FUNCTION public.portal_remove_review_invitation_preference() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = '' AS $$
BEGIN
  DELETE FROM public.portal_review_invitation_opt_outs WHERE issuer = NEW.issuer AND subject = NEW.subject;
  RETURN NEW;
END;
$$;

REVOKE ALL ON FUNCTION public.portal_remove_review_invitation_preference() FROM PUBLIC;

CREATE TRIGGER portal_remove_review_invitation_preference
AFTER INSERT ON public.portal_customer_deletions
FOR EACH ROW EXECUTE FUNCTION public.portal_remove_review_invitation_preference();
