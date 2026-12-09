// Pre-submission completeness checks for lessons (issue #59).
// Exact mirror of internal/rendering/completeness.go; tested against the shared
// contract cases in web/studio/test/contract/completeness.json.
// Saving a draft is never blocked by these checks; only submission is.
import { isApiError } from '../api/client';
import { t } from '../i18n';
import { BLANK, type LessonDocument, type LessonNode } from './lesson';

export const CHECK_CODES = [
  'objective_empty',
  'exercise_missing_solution',
  'image_alt_empty',
  'image_alt_filename',
] as const;

export type SubmissionCheckCode = (typeof CHECK_CODES)[number];

export interface SubmissionCheck {
  blockPath: string;
  code: string;
  message: string;
}

const KNOWN_CODES = new Set<string>(CHECK_CODES);

// Mirrors internal/rendering/completeness.go filenameExtPattern and cameraNamePattern.
const FILENAME_EXT = /^[A-Za-z0-9._/\\-]+\.(png|jpe?g|webp|gif|svg|heic|heif|bmp|tiff?|avif)$/i;
const CAMERA_NAME = /^(img|image|dsc|pxl|screenshot|capture|photo|scan|pic)[_-]?[0-9]+$/i;

const BLANK_CHARS = '[\t\n\v\f\r \u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000\uFEFF]';
const TRIM_BLANK = new RegExp(`^${BLANK_CHARS}+|${BLANK_CHARS}+$`, 'g');

function trimBlank(s: string): string {
  return s.replace(TRIM_BLANK, '');
}

function isFilenameAlt(alt: string, src: string): boolean {
  const trimmed = trimBlank(alt);
  if (trimmed === '') return false;
  const trimmedSrc = trimBlank(src);
  if (trimmedSrc !== '' && trimmed.toLowerCase() === trimmedSrc.toLowerCase()) return true;
  return FILENAME_EXT.test(trimmed) || CAMERA_NAME.test(trimmed);
}

/**
 * Runs the pre-submission completeness checks on doc in deterministic document
 * order (objective first, then pre-order traversal of blocks).
 */
export function checkSubmissionCompleteness(doc: LessonDocument): SubmissionCheck[] {
  const checks: SubmissionCheck[] = [];
  if (BLANK.test(doc.objective)) {
    checks.push({
      blockPath: 'objective',
      code: 'objective_empty',
      message: 'The lesson objective is empty.',
    });
  }
  const walk = (nodes: LessonNode[], prefix: string) => {
    nodes.forEach((n, i) => {
      const path = prefix === '' ? `blocks[${i}]` : `${prefix}.children[${i}]`;
      if (n.type === 'exercise') {
        const hasSolution = (n.children ?? []).some((ch) => ch.type === 'solution');
        if (!hasSolution) {
          checks.push({
            blockPath: path,
            code: 'exercise_missing_solution',
            message: 'This exercise has no solution.',
          });
        }
      } else if (n.type === 'image') {
        if (BLANK.test(n.alt ?? '')) {
          checks.push({
            blockPath: path,
            code: 'image_alt_empty',
            message: 'This image has no alternative text.',
          });
        } else if (isFilenameAlt(n.alt ?? '', n.src ?? '')) {
          checks.push({
            blockPath: path,
            code: 'image_alt_filename',
            message: 'Image alternative text must describe the image, not repeat a file name.',
          });
        }

      }
      if (n.children && n.children.length > 0) walk(n.children, path);
    });
  };
  walk(doc.blocks, '');
  return checks;
}

/** Extracts `checks` from a server `422 incomplete` ApiError, or returns []. */
export function parseServerSubmissionChecks(error: unknown): SubmissionCheck[] {
  if (!isApiError(error, 'incomplete')) return [];
  const raw = error.details.checks;
  if (!Array.isArray(raw)) return [];
  const out: SubmissionCheck[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const rec = item as Record<string, unknown>;
    if (typeof rec.blockPath === 'string' && typeof rec.code === 'string' && typeof rec.message === 'string') {
      out.push({ blockPath: rec.blockPath, code: rec.code, message: rec.message });
    }
  }
  return out;
}

function resolveNode(doc: LessonDocument | undefined, blockPath: string): { topIndex: number; node: LessonNode | null } | null {
  const match = /^blocks\[(\d+)\](.*)$/.exec(blockPath);
  if (!match) return null;
  const topIndex = Number(match[1]);
  if (!doc || topIndex < 0 || topIndex >= doc.blocks.length) return { topIndex, node: null };
  let node: LessonNode | undefined = doc.blocks[topIndex];
  const rest = match[2];
  const seg = /\.children\[(\d+)\]/g;
  let m: RegExpExecArray | null;
  while (node && (m = seg.exec(rest)) !== null) {
    node = node.children?.[Number(m[1])];
  }
  return { topIndex, node: node ?? null };
}

function kindLabel(type: string | undefined, code: string): string {
  if (type === 'exercise' || code === 'exercise_missing_solution') return t('lessons.completeness.kindExercise');
  if (type === 'image' || code === 'image_alt_empty' || code === 'image_alt_filename') return t('lessons.completeness.kindImage');
  return t('lessons.completeness.kindBlock');
}

/** Human-readable label for the block a check points to, in the interface language. */
export function describeBlockLocation(blockPath: string, code: string, doc?: LessonDocument): string {
  if (blockPath === 'objective') return t('lessons.completeness.locationObjective');
  const resolved = resolveNode(doc, blockPath);
  if (!resolved) return blockPath;
  const index = resolved.topIndex + 1;
  const kind = kindLabel(resolved.node?.type, code);
  const title = resolved.node?.title?.trim();
  if (title) return t('lessons.completeness.locationBlockTitled', { index, kind, title });
  return t('lessons.completeness.locationBlock', { index, kind });
}

/** Localized explanation of one completeness check, naming the block concerned. */
export function describeSubmissionCheck(check: SubmissionCheck, doc?: LessonDocument): string {
  const location = describeBlockLocation(check.blockPath, check.code, doc);
  if (KNOWN_CODES.has(check.code)) {
    return t(`lessons.completeness.${check.code as SubmissionCheckCode}`, { location });
  }
  return t('lessons.completeness.unknown', { location, detail: check.message });
}
