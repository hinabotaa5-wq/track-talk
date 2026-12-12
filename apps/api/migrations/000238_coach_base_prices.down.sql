DROP TRIGGER sync_coach_base_price ON coach_prices;
DROP FUNCTION sync_coach_base_price();
DROP TRIGGER sync_coach_base_price_application ON coach_price_applications;
DROP FUNCTION sync_coach_base_price_application();
DROP TRIGGER end_initial_coach_price_exception ON monthly_price_rate_state;
DROP FUNCTION end_initial_coach_price_exception();
DROP TABLE coach_price_exceptions;
DROP FUNCTION prevent_price_exception_revival();
DROP TABLE coach_base_prices;
DROP TABLE coach_base_price_applications;

DROP TABLE coach_invite_base_prices;
