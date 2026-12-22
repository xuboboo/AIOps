CREATE OR REPLACE VIEW effective_access AS
 SELECT DISTINCT am.user_id,b.group_id,p.permission,b.resource_type,b.resource_id
 FROM access_member am JOIN groups g ON am.group_id=g.id AND g.enabled
 JOIN users u ON u.id=am.user_id AND u.enabled
 JOIN bindings b ON b.group_id=g.id JOIN roles r ON r.id=b.role_id
 JOIN active_permission p ON p.permission=ANY(r.permissions)
 WHERE (b.resource_type='group' AND EXISTS(SELECT 1 FROM groups i WHERE i.id=b.resource_id AND i.enabled))
 OR (b.resource_type='connection' AND EXISTS(SELECT 1 FROM connections i WHERE i.id=b.resource_id AND i.enabled))
 OR EXISTS(SELECT 1 FROM resources x WHERE x.id=b.resource_id AND x.resource_type=b.resource_type AND x.state='active');
