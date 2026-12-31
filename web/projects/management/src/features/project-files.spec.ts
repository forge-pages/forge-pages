import { HttpErrorResponse } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { errorCode, message } from '../core/errors';
import { FilePreview, preview, previewRange, readableError } from './file-preview';
import { pathParts, siteFile } from './project-files';

const bytes = (text: string) => new TextEncoder().encode(text).buffer as ArrayBuffer;
const mib = 1 << 20;

describe('File preview', () => {
  it('asks for more of an image than of other files', () => {
    expect(previewRange('assets/app.js')).toBe('bytes=0-1048575');
    expect(previewRange('PHOTO.JPG')).toBe('bytes=0-5242879');
    expect(previewRange('png')).toBe('bytes=0-1048575');
    expect(previewRange('images.png/readme')).toBe('bytes=0-1048575');
  });
  it('shows text whatever it is called, and nothing else', () => {
    expect(preview('index.html', bytes('<script>'), null)).toMatchObject({ size: 8, text: '<script>', cut: false });
    expect(preview('LICENSE', bytes('größe'), 'bytes 0-6/7').text).toBe('größe');
    expect(preview('empty', null, null)).toMatchObject({ size: 0, text: '', cut: false });
    expect(preview('font.woff2', new Uint8Array([119, 0, 1]).buffer, null).text).toBeUndefined();
    expect(preview('latin1.txt', new Uint8Array([103, 114, 246, 223]).buffer, null).text).toBeUndefined();
  });
  it('accepts a character that the end of the range cut in half', () => {
    const part = bytes('aé').slice(0, 2);
    expect(preview('a.txt', part, 'bytes 0-1/900')).toEqual({ size: 900, image: undefined, text: 'a', cut: true });
    expect(preview('a.txt', part, null).text).toBeUndefined();
  });
  it('shows an image only with all of its bytes, and the source of an SVG', () => {
    const svg = preview('logo.svg', bytes('<svg/>'), 'bytes 0-5/6');
    expect(svg).toMatchObject({ image: 'data:image/svg+xml;base64,' + btoa('<svg/>'), text: '<svg/>' });
    expect(preview('big.png', new ArrayBuffer(5 * mib), `bytes 0-${5 * mib - 1}/${6 * mib}`).image).toBeUndefined();
    expect(preview('big.png', new Uint8Array(2 * mib).buffer, null).image).toMatch(/^data:image\/png;base64,AAAA/);
    expect(preview('page.html', bytes('<svg/>'), null).image).toBeUndefined();
  });
  it('reads the message of an error that arrives as bytes', () => {
    const body = { error: { code: 'deployment_not_found', message: 'deployment not found' } };
    const e = readableError(new HttpErrorResponse({ status: 404, error: bytes(JSON.stringify(body)) }));
    expect(errorCode(e)).toBe('deployment_not_found');
    expect(message(e)).toBe('deployment not found');
    expect(errorCode(readableError(new HttpErrorResponse({ status: 502, error: bytes('<html>') })))).toBeUndefined();
  });
  it('never renders markup, and falls back to text when an image is broken', async () => {
    const fixture = TestBed.createComponent(FilePreview);
    const element: HTMLElement = fixture.nativeElement;
    fixture.componentRef.setInput('path', 'docs/index.html');
    fixture.componentRef.setInput('file', preview('index.html', bytes('<b id="x">hi</b>'), null));
    fixture.componentRef.setInput('download', '/download');
    await fixture.whenStable();
    expect(element.querySelector('pre')!.textContent).toBe('<b id="x">hi</b>');
    expect(element.querySelector('#x')).toBeNull();
    expect(element.querySelector('a')!.getAttribute('download')).toBe('index.html');
    expect(element.textContent).not.toContain('Open on site');

    fixture.componentRef.setInput('path', 'docs/pointer.png');
    fixture.componentRef.setInput('file', preview('pointer.png', bytes('version https://git-lfs'), null));
    fixture.componentRef.setInput('site', 'https://docs.example.com/docs/pointer.png');
    await fixture.whenStable();
    expect(element.textContent).toContain('Open on site');
    element.querySelector('img')!.dispatchEvent(new Event('error'));
    await fixture.whenStable();
    expect(element.querySelector('img')).toBeNull();
    expect(element.querySelector('pre')!.textContent).toBe('version https://git-lfs');
  });
});

describe('File paths', () => {
  it('names every folder with its own path', () => {
    expect(pathParts('')).toEqual([]);
    expect(pathParts('a/b c/d.txt')).toEqual([
      { name: 'a', path: 'a' },
      { name: 'b c', path: 'a/b c' },
      { name: 'd.txt', path: 'a/b c/d.txt' },
    ]);
  });
  it('escapes a file on its site', () => {
    expect(siteFile('https://docs.example.com', 'a b/50%?#.html')).toBe(
      'https://docs.example.com/a%20b/50%25%3F%23.html',
    );
  });
});
