/*
 * What a node on the map *is*, and how to draw it.
 *
 * A service map of identical circles asks the reader to hold the whole system
 * in their head: which of these names is a database, which is a queue, which
 * one is the Java service that always garbage-collects at the hour. Somebody
 * who has worked here a year knows. Somebody on their first incident does not,
 * and that is the person the map has to be readable by.
 *
 * So a node is drawn as what it is. The shape says the category — a cylinder
 * is something that stores, a stack of bars is something that queues, a card is
 * something that runs code — and the monogram inside it says which one, in the
 * technology's own colour.
 *
 * Every fact here comes from the API's `facet`, which comes from attributes the
 * instrumentation set: `db.system`, `messaging.system`, `telemetry.sdk.language`.
 * Nothing is guessed from the name. A service called `postgres-proxy` is a
 * service, and drawing it as a database because of its spelling would be the
 * map inventing a fact about the system it is supposed to be reporting.
 */

import type { TopologyNode } from '../lib/api'

/** The five things a node can be, which is as many silhouettes as anybody can
 *  tell apart at a glance on a crowded graph. */
export type EntityShape = 'service' | 'database' | 'cache' | 'queue' | 'external'

export interface Technology {
  /** Stable id, used as a React key and as the catalogue suffix. */
  id: string
  /** The product's own name, which is not translated: PostgreSQL is
   *  PostgreSQL in every locale. */
  label: string
  /** Two characters, because three do not fit inside a node at the zoom where
   *  a map of forty services fits on a screen. */
  mono: string
  shape: EntityShape
  /** The technology's own hue, for the icon only. The body of the node stays
   *  the health colour: one thing on the screen says how it is doing, and it
   *  must not be competing with a brand palette. */
  accent: string
}

/* Storage, brokers and caches, keyed by the `db.system` / `messaging.system`
   values the OpenTelemetry semantic conventions define. The keys are what
   arrives; the aliases below map the spellings that also arrive. */
const TECHNOLOGIES: Record<string, Technology> = {
  postgresql: { id: 'postgresql', label: 'PostgreSQL', mono: 'PG', shape: 'database', accent: '#5b9bd5' },
  mysql: { id: 'mysql', label: 'MySQL', mono: 'MY', shape: 'database', accent: '#e48e00' },
  mariadb: { id: 'mariadb', label: 'MariaDB', mono: 'MA', shape: 'database', accent: '#c0765a' },
  mssql: { id: 'mssql', label: 'SQL Server', mono: 'MS', shape: 'database', accent: '#cc5555' },
  oracle: { id: 'oracle', label: 'Oracle', mono: 'OR', shape: 'database', accent: '#f04a3f' },
  sqlite: { id: 'sqlite', label: 'SQLite', mono: 'SL', shape: 'database', accent: '#7aa6c2' },
  mongodb: { id: 'mongodb', label: 'MongoDB', mono: 'MG', shape: 'database', accent: '#4faa41' },
  cassandra: { id: 'cassandra', label: 'Cassandra', mono: 'CA', shape: 'database', accent: '#69b4e0' },
  cosmosdb: { id: 'cosmosdb', label: 'Cosmos DB', mono: 'CO', shape: 'database', accent: '#4aa8e0' },
  dynamodb: { id: 'dynamodb', label: 'DynamoDB', mono: 'DY', shape: 'database', accent: '#4d72d6' },
  clickhouse: { id: 'clickhouse', label: 'ClickHouse', mono: 'CH', shape: 'database', accent: '#f5c944' },
  elasticsearch: { id: 'elasticsearch', label: 'Elasticsearch', mono: 'ES', shape: 'database', accent: '#59c2a4' },
  opensearch: { id: 'opensearch', label: 'OpenSearch', mono: 'OS', shape: 'database', accent: '#6fb1d6' },
  influxdb: { id: 'influxdb', label: 'InfluxDB', mono: 'IN', shape: 'database', accent: '#8f7ae8' },
  neo4j: { id: 'neo4j', label: 'Neo4j', mono: 'N4', shape: 'database', accent: '#5fb6e8' },
  couchbase: { id: 'couchbase', label: 'Couchbase', mono: 'CB', shape: 'database', accent: '#e05a5a' },

  redis: { id: 'redis', label: 'Redis', mono: 'RD', shape: 'cache', accent: '#e8584c' },
  memcached: { id: 'memcached', label: 'Memcached', mono: 'MC', shape: 'cache', accent: '#7fa8c9' },
  hazelcast: { id: 'hazelcast', label: 'Hazelcast', mono: 'HZ', shape: 'cache', accent: '#e8a13c' },

  kafka: { id: 'kafka', label: 'Kafka', mono: 'KA', shape: 'queue', accent: '#b9c3d6' },
  rabbitmq: { id: 'rabbitmq', label: 'RabbitMQ', mono: 'RB', shape: 'queue', accent: '#ff7a45' },
  nats: { id: 'nats', label: 'NATS', mono: 'NA', shape: 'queue', accent: '#5fc7a8' },
  pulsar: { id: 'pulsar', label: 'Pulsar', mono: 'PU', shape: 'queue', accent: '#4fa8e8' },
  activemq: { id: 'activemq', label: 'ActiveMQ', mono: 'AM', shape: 'queue', accent: '#9aa6c4' },
  sqs: { id: 'sqs', label: 'Amazon SQS', mono: 'SQ', shape: 'queue', accent: '#e07ab8' },
  servicebus: { id: 'servicebus', label: 'Service Bus', mono: 'SB', shape: 'queue', accent: '#5b9bd5' },
  pubsub: { id: 'pubsub', label: 'Pub/Sub', mono: 'PS', shape: 'queue', accent: '#e8a13c' },
}

/* The same technology arrives under more than one spelling: the conventions
   were renamed once, and vendors never all moved at the same time. Mapping
   them here rather than at ingest keeps the raw attribute intact — the trace
   still says exactly what the library said. */
const TECHNOLOGY_ALIASES: Record<string, string> = {
  postgres: 'postgresql',
  psql: 'postgresql',
  'aws.dynamodb': 'dynamodb',
  'aws.sqs': 'sqs',
  'azure.servicebus': 'servicebus',
  'azure.cosmosdb': 'cosmosdb',
  'gcp.pubsub': 'pubsub',
  'google.pubsub': 'pubsub',
  microsoft_sql_server: 'mssql',
  sqlserver: 'mssql',
  mongo: 'mongodb',
  elastic: 'elasticsearch',
  amqp: 'rabbitmq',
  rabbit: 'rabbitmq',
}

/* What a service is written in, keyed by `telemetry.sdk.language`, which is the
   one attribute every OpenTelemetry SDK sets about itself. */
const LANGUAGES: Record<string, Technology> = {
  go: { id: 'go', label: 'Go', mono: 'GO', shape: 'service', accent: '#66d0e8' },
  java: { id: 'java', label: 'Java', mono: 'JV', shape: 'service', accent: '#e8804a' },
  kotlin: { id: 'kotlin', label: 'Kotlin', mono: 'KT', shape: 'service', accent: '#b07ae8' },
  scala: { id: 'scala', label: 'Scala', mono: 'SC', shape: 'service', accent: '#e05a5a' },
  python: { id: 'python', label: 'Python', mono: 'PY', shape: 'service', accent: '#ffd54a' },
  nodejs: { id: 'nodejs', label: 'Node.js', mono: 'JS', shape: 'service', accent: '#7ac96b' },
  dotnet: { id: 'dotnet', label: '.NET', mono: 'NE', shape: 'service', accent: '#a07ae8' },
  ruby: { id: 'ruby', label: 'Ruby', mono: 'RU', shape: 'service', accent: '#e8586a' },
  php: { id: 'php', label: 'PHP', mono: 'PH', shape: 'service', accent: '#8b93d6' },
  rust: { id: 'rust', label: 'Rust', mono: 'RS', shape: 'service', accent: '#e8a366' },
  cpp: { id: 'cpp', label: 'C++', mono: 'C+', shape: 'service', accent: '#7aa6e8' },
  erlang: { id: 'erlang', label: 'Erlang', mono: 'ER', shape: 'service', accent: '#d47ab0' },
  elixir: { id: 'elixir', label: 'Elixir', mono: 'EX', shape: 'service', accent: '#a78be8' },
  swift: { id: 'swift', label: 'Swift', mono: 'SW', shape: 'service', accent: '#f0803c' },
  webjs: { id: 'webjs', label: 'Browser', mono: 'WB', shape: 'service', accent: '#f5c944' },
}

const LANGUAGE_ALIASES: Record<string, string> = {
  javascript: 'nodejs',
  typescript: 'nodejs',
  node: 'nodejs',
  js: 'nodejs',
  'c#': 'dotnet',
  csharp: 'dotnet',
  net: 'dotnet',
  'c++': 'cpp',
  py: 'python',
  golang: 'go',
}

/* What is left when nothing said anything: still drawn as what the call into
   it was, because "reached over HTTP" is a real fact even when the far end is
   anonymous. These are the fallbacks, and they are deliberately grey — a node
   the instrumentation could not describe should not look as confident as one
   it could. */
const UNKNOWN: Record<EntityShape, Technology> = {
  service: { id: 'service', label: 'Service', mono: '· ·', shape: 'service', accent: '#8ba0c4' },
  database: { id: 'database', label: 'Database', mono: 'DB', shape: 'database', accent: '#8ba0c4' },
  cache: { id: 'cache', label: 'Cache', mono: '≡', shape: 'cache', accent: '#8ba0c4' },
  queue: { id: 'queue', label: 'Queue', mono: 'MQ', shape: 'queue', accent: '#8ba0c4' },
  external: { id: 'external', label: 'External', mono: '↗', shape: 'external', accent: '#8ba0c4' },
}

/** How a call was made, for a node that never reported for itself. */
const SHAPE_BY_CONNECTION: Record<string, EntityShape> = {
  db: 'database',
  messaging: 'queue',
  grpc: 'external',
  http: 'external',
}

function normalise(value: string): string {
  return value.trim().toLowerCase().replace(/\s+/g, '_')
}

/** The technology a `db.system` or `messaging.system` names, or undefined. */
export function technologyOf(system: string): Technology | undefined {
  const key = normalise(system)
  return TECHNOLOGIES[key] ?? TECHNOLOGIES[TECHNOLOGY_ALIASES[key] ?? '']
}

/** The technology a `telemetry.sdk.language` names, or undefined. */
export function languageOf(language: string): Technology | undefined {
  const key = normalise(language)
  return LANGUAGES[key] ?? LANGUAGES[LANGUAGE_ALIASES[key] ?? '']
}

/**
 * What to draw for one node.
 *
 * The order is the order of confidence. A technology the calls named beats a
 * language the resource named — a node that is both is a database somebody
 * instrumented — and both beat the shape of the connection, which is all that
 * is left when the instrumentation said nothing at all.
 */
export function identify(node: Pick<TopologyNode, 'kind' | 'facet' | 'connection_type'>): Technology {
  const technology = node.facet?.technology ? technologyOf(node.facet.technology) : undefined
  if (technology) return technology

  const language = node.facet?.language ? languageOf(node.facet.language) : undefined
  if (language) return language

  if (node.kind === 'service') return UNKNOWN.service
  return UNKNOWN[SHAPE_BY_CONNECTION[node.connection_type ?? ''] ?? 'external']
}

/**
 * The sentence under the name in the detail panel.
 *
 * Built out of what was actually reported rather than from a template with
 * blanks in it: a service whose SDK never set a runtime gets "Go", not "Go on
 * unknown", and a node nothing described at all gets nothing rather than a row
 * of dashes.
 */
export function describe(node: Pick<TopologyNode, 'kind' | 'facet' | 'connection_type'>): string[] {
  const parts: string[] = []
  const facet = node.facet

  if (facet?.technology) parts.push(technologyOf(facet.technology)?.label ?? facet.technology)
  if (facet?.language) parts.push(languageOf(facet.language)?.label ?? facet.language)
  if (facet?.runtime) {
    parts.push(facet.runtime_version ? `${facet.runtime} ${facet.runtime_version}` : facet.runtime)
  }
  return parts
}
