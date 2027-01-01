export interface CorpusObject {
  bucket?: string;
  key: string;
  body: string;
  contentType?: string;
  metadata?: Record<string, string>;
}

export interface CorpusPart {
  number: number;
  body: string;
  repeat?: number;
}

export interface CorpusPage {
  contents?: string[];
  commonPrefixes?: string[];
  keyCount: number;
  isTruncated: boolean;
  /** The classic ListObjects cursor this page must report. */
  nextMarker?: string;
}

export interface CorpusExpectation {
  deleted?: string[];
  status: number;
  body?: string;
  contentType?: string;
  metadata?: Record<string, string>;
  errorCode?: string;
  etag?: string;
  bodyLength?: number;
  checksumAlgorithm?: string;
  checksumValue?: string;
  /**
   * The full header value: "bytes 0-4/10" for a satisfied range, or
   * "bytes star-slash 10" — the star form — for an unsatisfiable one. Spelled
   * out in words because a literal asterisk-slash pair closes a JSDoc comment.
   */
  contentRange?: string;
  contents?: string[];
  commonPrefixes?: string[];
  keyCount?: number;
  isTruncated?: boolean;
  pages?: CorpusPage[];
  partNumbers?: number[];
}

export interface CorpusCase {
 continuationToken?: string;
 method?: string;
  tagging?: string;
  responseContentType?: string;
 virtualHost?: boolean;
 signingOffsetSeconds?: number;
  multipartFailure?: string;
  deleteKeys?: string[];
  quiet?: boolean;
  id: string;
  operation: string;
  bucket: string;
  key?: string;
  body?: string;
  contentType?: string;
  metadata?: Record<string, string>;
  setup?: CorpusObject[];
  expect: CorpusExpectation;
  ifNoneMatch?: string;
  ifMatch?: string;
  contentMD5?: string;
  checksumAlgorithm?: string;
  checksumValue?: string;
  prefix?: string;
  delimiter?: string;
  maxKeys?: number;
  encodingType?: string;
  /** The classic ListObjects cursor: it names a row of the listing, which may be a common prefix. */
  marker?: string;
  sourceBucket?: string;
  sourceKey?: string;
  destinationBucket?: string;
  destinationKey?: string;
  metadataDirective?: string;
  copySourceIfMatch?: string;
  copySourceIfNoneMatch?: string;
  parts?: CorpusPart[];
  listMultipartUploads?: boolean;
  /** A raw HTTP Range header value, sent verbatim. */
  range?: string;
}

export interface Corpus {
  version: number;
  cases: CorpusCase[];
}
