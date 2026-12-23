import { test } from 'node:test'
import assert from 'node:assert/strict'

interface MediaModule {
  placeMedia: (html: string, media: { hasVideo: boolean; imageCount: number }) => MediaSegment[]
  splitTopLevelBlocks: (html: string) => string[]
}

type MediaSegment = { type: 'text'; html: string } | { type: 'video' } | { type: 'image'; index: number }

// splitTopLevelBlocks is new: a variable path keeps RED a runtime failure.
const modulePath: string = '../src/lib/media-placement'
const load = async () => (await import(modulePath)) as MediaModule

const P = (...names: string[]) => names.map((name) => `<p>${name}</p>`).join('')

function text(...names: string[]): MediaSegment {
  return { type: 'text', html: P(...names) }
}

function video(): MediaSegment {
  return { type: 'video' }
}

function image(index: number): MediaSegment {
  return { type: 'image', index }
}

test('splitTopLevelBlocks splits paragraphs and headings and keeps inline markup inside', async () => {
  const { splitTopLevelBlocks } = await load()
  const blocks = [
    '<p>a <strong>b <em>c</em></strong><br>d</p>',
    '<h2>Тема</h2>',
    '<h3><a href="/x">Мала</a></h3>',
    '<p><q>«e»</q></p>',
  ]

  assert.deepEqual(splitTopLevelBlocks(blocks.join('')), blocks)
  assert.deepEqual(splitTopLevelBlocks(`${blocks[0]}\n  ${blocks[1]}\n`), blocks.slice(0, 2))
  assert.deepEqual(splitTopLevelBlocks(''), [])
  assert.deepEqual(splitTopLevelBlocks('  \n '), [])
})

const cases: Array<{ name: string; html: string; video: boolean; images: number; expected: MediaSegment[] }> = [
  { name: 'no media keeps one text segment', html: P('P1', 'P2'), video: false, images: 0, expected: [text('P1', 'P2')] },
  { name: 'empty text without media', html: '', video: false, images: 0, expected: [] },
  { name: 'whitespace text without media', html: '  \n ', video: false, images: 0, expected: [] },
  { name: 'video after one block', html: P('A'), video: true, images: 0, expected: [text('A'), video()] },
  { name: 'video between two blocks', html: P('A', 'B'), video: true, images: 0, expected: [text('A'), video(), text('B')] },
  { name: 'video after two of three blocks', html: P('A', 'B', 'C'), video: true, images: 0, expected: [text('A', 'B'), video(), text('C')] },
  {
    name: 'video in the middle of six blocks',
    html: P('P1', 'P2', 'P3', 'P4', 'P5', 'P6'),
    video: true,
    images: 0,
    expected: [text('P1', 'P2', 'P3'), video(), text('P4', 'P5', 'P6')],
  },
  {
    name: 'two images through four blocks',
    html: P('P1', 'P2', 'P3', 'P4'),
    video: false,
    images: 2,
    expected: [text('P1'), image(0), text('P2', 'P3'), image(1), text('P4')],
  },
  {
    name: 'video between two images',
    html: P('P1', 'P2', 'P3', 'P4'),
    video: true,
    images: 2,
    expected: [text('P1'), image(0), text('P2'), video(), text('P3'), image(1), text('P4')],
  },
  { name: 'images sharing one gap', html: P('P1'), video: false, images: 3, expected: [text('P1'), image(0), image(1), image(2)] },
  { name: 'video before image on a shared gap', html: P('P1'), video: true, images: 1, expected: [text('P1'), video(), image(0)] },
  {
    name: 'video before image between two blocks',
    html: P('P1', 'P2'),
    video: true,
    images: 1,
    expected: [text('P1'), video(), image(0), text('P2')],
  },
  {
    name: 'more images than blocks',
    html: P('P1', 'P2'),
    video: false,
    images: 5,
    expected: [text('P1'), image(0), image(1), image(2), image(3), text('P2'), image(4)],
  },
  { name: 'empty text with video and images', html: '', video: true, images: 2, expected: [video(), image(0), image(1)] },
  { name: 'empty text with images', html: '', video: false, images: 2, expected: [image(0), image(1)] },
  { name: 'empty text with a video', html: '', video: true, images: 0, expected: [video()] },
  {
    name: 'headings count as blocks',
    html: '<h2>T</h2><p>A</p><h3>S</h3><p>B</p>',
    video: true,
    images: 0,
    expected: [{ type: 'text', html: '<h2>T</h2><p>A</p>' }, video(), { type: 'text', html: '<h3>S</h3><p>B</p>' }],
  },
  {
    name: 'lines of a paragraph are places for a video',
    html: '<p>a<br>b<br>c<br>d</p>',
    video: true,
    images: 0,
    expected: [text('a<br>b'), video(), text('c<br>d')],
  },
  {
    name: 'lines and paragraphs are counted together',
    html: '<p>A<br>B<br>C</p><p>D</p>',
    video: true,
    images: 0,
    expected: [text('A<br>B'), video(), text('C', 'D')],
  },
  {
    name: 'images between lines of mixed blocks',
    html: '<h2>T</h2><p>a<br>b<br>c</p>',
    video: false,
    images: 2,
    expected: [{ type: 'text', html: '<h2>T</h2>' }, image(0), text('a<br>b'), image(1), text('c')],
  },
  {
    name: 'no media keeps line breaks, double ones included',
    html: '<p>a<br><br>b<br>c</p><h2>T</h2><p>d</p>',
    video: false,
    images: 0,
    expected: [{ type: 'text', html: '<p>a<br><br>b<br>c</p><h2>T</h2><p>d</p>' }],
  },
  {
    name: 'a line break inside an inline tag does not split it',
    html: '<p><strong>a<br>b</strong></p>',
    video: true,
    images: 0,
    expected: [text('<strong>a<br>b</strong>'), video()],
  },
  {
    name: 'only the line break outside an inline tag splits',
    html: '<p><strong>a<br>b</strong><br>c</p>',
    video: true,
    images: 0,
    expected: [text('<strong>a<br>b</strong>'), video(), text('c')],
  },
]

for (const { name, html, video: hasVideo, images, expected } of cases) {
  test(`placeMedia: ${name}`, async () => {
    const { placeMedia } = await load()

    assert.deepEqual(placeMedia(html, { hasVideo, imageCount: images }), expected)
  })
}
