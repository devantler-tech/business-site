CREATE TABLE public.portal_website_materials (
  order_id text PRIMARY KEY REFERENCES public.portal_orders(id) ON DELETE CASCADE,
  revision text NOT NULL CHECK (revision ~ '^[A-Z2-7]{26}$'),
  business text NOT NULL CHECK (char_length(business) <= 1000),
  services text NOT NULL CHECK (char_length(services) <= 1000),
  contact text NOT NULL CHECK (char_length(contact) <= 1000),
  other text NOT NULL CHECK (char_length(other) <= 1000)
);
REVOKE ALL ON public.portal_website_materials FROM PUBLIC;

-- A withdrawal and removal of its draft commit together. The runtime has no
-- general DELETE privilege on private website materials.
CREATE FUNCTION public.portal_remove_withdrawn_website_materials() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  DELETE FROM public.portal_website_materials WHERE order_id=NEW.order_id;
  RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_remove_withdrawn_website_materials() FROM PUBLIC;
CREATE TRIGGER portal_remove_withdrawn_website_materials AFTER INSERT ON public.portal_order_withdrawals
FOR EACH ROW EXECUTE FUNCTION public.portal_remove_withdrawn_website_materials();
