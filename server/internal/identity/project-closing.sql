-- Money that was paid, returned or disputed stays for bookkeeping. So does an
-- invoice that was issued and then closed or credited: part of it may have been
-- paid. An invoice from outside the portal cannot tell whether it was paid.
CREATE FUNCTION public.portal_project_paid(items text[], purchases text[]) RETURNS boolean
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
 SELECT EXISTS (SELECT 1 FROM public.portal_order_charges WHERE order_id=ANY(purchases)
     AND (state='settled' OR void_at IS NOT NULL))
   OR EXISTS (SELECT 1 FROM public.portal_card_money WHERE order_id=ANY(purchases))
   OR EXISTS (SELECT 1 FROM public.portal_card_refund_observations WHERE order_id=ANY(purchases))
   OR EXISTS (SELECT 1 FROM public.portal_charge_reversals WHERE order_id=ANY(purchases))
   OR EXISTS (SELECT 1 FROM public.portal_withdrawal_settlements WHERE order_id=ANY(purchases))
   OR EXISTS (SELECT 1 FROM public.portal_invoices WHERE request_id=ANY(items))
$$;
REVOKE ALL ON FUNCTION public.portal_project_paid(text[],text[]) FROM PUBLIC;

-- An invoice still owed, an open checkout or a running subscription. A company
-- test order only ever reaches Stripe's test mode, so it never owes anything.
CREATE FUNCTION public.portal_order_owed(purchase text) RETURNS boolean
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
 SELECT coalesce((SELECT NOT o.company_test_checkout AND (open_payment)
 FROM public.portal_orders o
 LEFT JOIN public.portal_order_withdrawals w ON w.order_id=o.id
 LEFT JOIN effective_ends e ON e.order_id=o.id
 WHERE o.id=purchase),false)
$$;
REVOKE ALL ON FUNCTION public.portal_order_owed(text) FROM PUBLIC;
