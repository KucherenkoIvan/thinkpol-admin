-- a machine had or hadn't a map; now it is which one, and any version is older than the last
UPDATE space SET body = CAST(replace(replace(CAST(body AS text), '"HasMap":true', '"HasMap":1'), '"HasMap":false', '"HasMap":0') AS blob);
