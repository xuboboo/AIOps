CREATE TABLE folders(
 id text PRIMARY KEY, library_id text NOT NULL REFERENCES records, parent text NOT NULL DEFAULT '',
 name text NOT NULL, position int NOT NULL DEFAULT 0, restricted_to text[] NOT NULL DEFAULT '{}',
 deleted_at timestamptz, version int NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX active_folder ON folders(library_id,parent,name) WHERE deleted_at IS NULL;
CREATE TABLE documents(
 id text PRIMARY KEY, library_id text NOT NULL REFERENCES records, folder text NOT NULL DEFAULT '',
 name text NOT NULL, position int NOT NULL DEFAULT 0, restricted_to text[] NOT NULL DEFAULT '{}',
 version integer NOT NULL, format text NOT NULL, state text NOT NULL DEFAULT 'ready',
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(), deleted_at timestamptz, deleted_by text,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX active_path ON documents(library_id,folder,name) WHERE deleted_at IS NULL;
CREATE TABLE versions (
 document text NOT NULL REFERENCES documents, version int NOT NULL, title text NOT NULL,author text NOT NULL, summary text NOT NULL,
 object jsonb NOT NULL,line_count int NOT NULL DEFAULT 0, available_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(document,version)
);
CREATE TABLE passages (
 document text NOT NULL,version int NOT NULL,position int NOT NULL,heading text NOT NULL,body text NOT NULL,
 PRIMARY KEY(document,version,position),FOREIGN KEY(document,version) REFERENCES versions
);
CREATE TABLE personal (subject text NOT NULL,library_id text NOT NULL REFERENCES records,favorite boolean NOT NULL DEFAULT false,
 recent timestamptz,PRIMARY KEY(subject,library_id));
CREATE TABLE drafts(subject text NOT NULL,library_id text NOT NULL REFERENCES records,document text NOT NULL,
 object jsonb NOT NULL,base int NOT NULL,updated_at timestamptz DEFAULT now(),PRIMARY KEY(subject,library_id,document));
CREATE TABLE attachments(id text PRIMARY KEY,document text NOT NULL REFERENCES documents,name text NOT NULL,object jsonb NOT NULL,created_at timestamptz DEFAULT now());
CREATE TABLE library_links(library_id text NOT NULL REFERENCES records,business_id text NOT NULL,environment text NOT NULL,
 attached_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(library_id,business_id));
