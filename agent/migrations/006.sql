-- 旧节点即便停服也不进入待部署状态。
ALTER TABLE meta ADD COLUMN waiting_for_ocserv INTEGER NOT NULL DEFAULT 0;
