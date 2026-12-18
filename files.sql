SELECT json_group_array(json_object(
 'id',id,'filename',filename,'mime_type',mime_type,'size',length(data),'cid',nullif(cid,'')
 ) ORDER BY rowid)
 FROM attachments WHERE message_id=m.id
