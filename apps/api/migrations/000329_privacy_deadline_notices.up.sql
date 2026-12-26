-- mail_sends は7日で消えるため、通知した期限を請求にも残す。延長・異議は別の期限。
ALTER TABLE privacy_rights_requests
    ADD COLUMN reminded_deadline timestamptz,
    ADD COLUMN overdue_notified_deadline timestamptz;
