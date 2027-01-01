import { HlmTabsImports } from '@spartan-ng/helm/tabs';
import { NgTemplateOutlet } from '@angular/common';
import { Component, computed, input, linkedSignal } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { size } from '../core/ui';

// How much of a file is read to show it. An image needs all of its bytes.
const textLimit = 1 << 20;
const imageLimit = 5 << 20;
const images = new Map([
  ['png', 'image/png'],
  ['jpg', 'image/jpeg'],
  ['jpeg', 'image/jpeg'],
  ['gif', 'image/gif'],
  ['webp', 'image/webp'],
  ['avif', 'image/avif'],
  ['ico', 'image/x-icon'],
  ['svg', 'image/svg+xml'],
]);

export function baseName(path: string) {
  return path.slice(path.lastIndexOf('/') + 1);
}
function imageType(path: string) {
  return images.get(
    baseName(path)
      .match(/\.([^.]+)$/)?.[1]
      .toLowerCase() ?? '',
  );
}
// The part of a file to request.
export function previewRange(path: string) {
  return 'bytes=0-' + ((imageType(path) ? imageLimit : textLimit) - 1);
}

// A file as the page shows it. Site files are untrusted: their bytes only ever become text, or a `data:` URL for an
// <img>, where nothing in an SVG runs.
export type Preview = { size: number; image?: string; text?: string; cut?: boolean };

// Reads the start of a file, or all of it. `range` is the response's Content-Range, if it has one.
export function preview(path: string, body: ArrayBuffer | null, range: string | null): Preview {
  const bytes = new Uint8Array(body ?? new ArrayBuffer(0));
  const total = Number(range?.match(/\/(\d+)$/)?.[1] ?? bytes.length);
  const type = imageType(path);
  const start = bytes.subarray(0, textLimit);
  const cut = total > start.length;
  return {
    size: total,
    image: type && bytes.length && bytes.length === total ? dataUrl(type, bytes) : undefined,
    text: decode(start, cut),
    cut,
  };
}

// Text is valid UTF-8 without NUL. The end of a part can fall inside a character.
function decode(bytes: Uint8Array, cut: boolean) {
  if (bytes.includes(0)) return undefined;
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes, { stream: cut });
  } catch {
    return undefined;
  }
}

function dataUrl(type: string, bytes: Uint8Array) {
  let binary = '';
  for (let i = 0; i < bytes.length; i += 0x8000) binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return 'data:' + type + ';base64,' + btoa(binary);
}

// An error answers a request for bytes with bytes. This makes its JSON readable again.
export function readableError(e: unknown) {
  if (!(e instanceof HttpErrorResponse) || typeof e.error?.byteLength !== 'number') return e;
  let error: unknown;
  try {
    error = JSON.parse(new TextDecoder().decode(e.error));
  } catch {
    // Not from the API, so there is no message in it.
  }
  return new HttpErrorResponse({ error, status: e.status, statusText: e.statusText, url: e.url ?? undefined });
}

// One file: a preview when it is text or an image, and always its download.
@Component({
  selector: 'fp-file-preview',
  imports: [HlmTabsImports, NgTemplateOutlet, HlmButton, HlmCardImports, NgIcon],
  host: { class: 'block min-w-0' },
  template: `
    <section hlmCard>
      <div hlmCardHeader>
        <h3 hlmCardTitle class="break-all" translate="no">{{ name() }}</h3>
        <p hlmCardDescription>{{ size(file().size) }}</p>
      </div>
      <div hlmCardContent class="grid min-w-0 gap-4">
        <div class="flex flex-wrap gap-2">
          <a hlmBtn variant="outline" size="sm" [href]="download()" [attr.download]="name()"
            ><ng-icon name="lucideDownload" aria-hidden="true" />Download</a
          >
          @if (site(); as url) {
            <a hlmBtn variant="outline" size="sm" [href]="url" target="_blank" rel="noopener noreferrer"
              >Open on site<ng-icon name="lucideExternalLink" aria-hidden="true"
            /></a>
          }
        </div>
        <ng-template #picture>
          <img class="mx-auto max-h-[70vh] max-w-full" [src]="image()" [alt]="name()" (error)="broken.set(true)" />
        </ng-template>
        @if (image() && file().text !== undefined) {
          <hlm-tabs tab="preview"
            ><hlm-tabs-list aria-label="File view"
              ><button hlmTabsTrigger="preview">Preview</button
              ><button hlmTabsTrigger="source">Source</button></hlm-tabs-list
            >
            <div class="focus-visible:ring-2 focus-visible:ring-ring" hlmTabsContent="preview">
              <ng-container *ngTemplateOutlet="picture" />
            </div>
            <div class="focus-visible:ring-2 focus-visible:ring-ring" hlmTabsContent="source">
              <ng-container *ngTemplateOutlet="contents" /></div
          ></hlm-tabs>
        } @else if (image()) {
          <ng-container *ngTemplateOutlet="picture" />
        } @else {
          <ng-container *ngTemplateOutlet="contents" />
        }
        <ng-template #contents>
          @if (file().text === '') {
            <p class="text-muted-foreground text-xs">This file is empty.</p>
          } @else if (file().text; as text) {
            @if (file().cut) {
              <p class="text-muted-foreground text-xs">Only the start is shown. Download the file to see all of it.</p>
            }
            <!-- Scrolls on its own, so the keyboard has to reach it. -->
            <pre
              class="bg-muted/50 focus-visible:ring-ring/50 max-h-[70vh] overflow-auto border p-3 text-xs outline-none focus-visible:ring-2"
              role="region"
              tabindex="0"
              translate="no"
              [attr.aria-label]="'Contents of ' + name()"
            ><code>{{ text }}</code></pre>
          } @else {
            <p class="text-muted-foreground text-xs">No preview for this file. Download it to open it.</p>
          }
        </ng-template>
      </div>
    </section>
  `,
})
export class FilePreview {
  readonly path = input.required<string>();
  readonly file = input.required<Preview>();
  readonly download = input.required<string>();
  // Where visitors get this file, while its deployment is active.
  readonly site = input<string>();
  readonly name = computed(() => baseName(this.path()));
  // Each file starts as an image again, until the browser can't read it.
  readonly broken = linkedSignal({ source: this.path, computation: () => false });

  readonly image = computed(() => (this.broken() ? undefined : this.file().image));
  readonly size = size;
}
