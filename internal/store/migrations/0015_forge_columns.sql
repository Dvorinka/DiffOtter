-- +goose Up
ALTER TABLE installations ADD COLUMN forge TEXT NOT NULL DEFAULT 'github';
ALTER TABLE installations DROP CONSTRAINT installations_pkey;
ALTER TABLE installations ADD PRIMARY KEY (forge, id);

ALTER TABLE repositories ADD COLUMN forge TEXT NOT NULL DEFAULT 'github';
ALTER TABLE repositories DROP CONSTRAINT repositories_installation_id_provider_repository_id_key;
ALTER TABLE repositories ADD CONSTRAINT repositories_forge_installation_provider_key UNIQUE (forge, installation_id, provider_repository_id);

ALTER TABLE deliveries ADD COLUMN forge TEXT NOT NULL DEFAULT 'github';
ALTER TABLE deliveries DROP CONSTRAINT deliveries_delivery_id_key;
ALTER TABLE deliveries ADD CONSTRAINT deliveries_forge_delivery_id_key UNIQUE (forge, delivery_id);

-- +goose Down
ALTER TABLE deliveries DROP CONSTRAINT deliveries_forge_delivery_id_key;
ALTER TABLE deliveries DROP COLUMN forge;
ALTER TABLE deliveries ADD CONSTRAINT deliveries_delivery_id_key UNIQUE (delivery_id);

ALTER TABLE repositories DROP CONSTRAINT repositories_forge_installation_provider_key;
ALTER TABLE repositories DROP COLUMN forge;
ALTER TABLE repositories ADD CONSTRAINT repositories_installation_id_provider_repository_id_key UNIQUE (installation_id, provider_repository_id);

ALTER TABLE installations DROP CONSTRAINT installations_pkey;
ALTER TABLE installations DROP COLUMN forge;
ALTER TABLE installations ADD PRIMARY KEY (id);
