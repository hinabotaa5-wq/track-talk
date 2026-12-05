-- 本体 #1205：ニックネームは常に非公開にする。プロフィール画面の「投稿にニックネームを公開する」を廃止したので、
-- これまで公開にしていた人も含めて全員を非公開（false）にそろえる。列そのものは残す（DROP しない）。
UPDATE profiles SET nickname_public = false WHERE nickname_public;
