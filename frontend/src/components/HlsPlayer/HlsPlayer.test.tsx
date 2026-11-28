import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { HlsPlayer } from './HlsPlayer'

describe('HlsPlayer 自适应清晰度选项', () => {
  it('存在 master.m3u8 时默认选择自动并列出全部可用清晰度档位', () => {
    render(
      <HlsPlayer
        part={{
          id: '100',
          part_index: 1,
          title: '第一集',
          duration_sec: 120,
          transcode_status: 2,
          hls_master_url: '/storage/hls/1/100/master.m3u8',
          hls_1080p_url: '/storage/hls/1/100/1080p/index.m3u8',
          hls_720p_url: '/storage/hls/1/100/720p/index.m3u8',
          hls_480p_url: '/storage/hls/1/100/480p/index.m3u8',
          hls_360p_url: '/storage/hls/1/100/360p/index.m3u8',
        }}
      />,
    )

    const select = screen.getByLabelText('切换清晰度') as HTMLSelectElement
    expect(select.value).toBe('auto')
    const options = Array.from(select.options).map((opt) => opt.textContent)
    expect(options).toEqual(['自动', '1080P 高清', '720P 高清', '480P 清晰', '360P 流畅'])
  })

  it('缺少 master.m3u8 时优先回退 480P 起播避免弱网直接锁定 1080P', () => {
    render(
      <HlsPlayer
        part={{
          id: '101',
          part_index: 1,
          title: '旧版分片',
          duration_sec: 60,
          transcode_status: 2,
          hls_1080p_url: '/storage/hls/1/101/1080p/index.m3u8',
          hls_720p_url: '/storage/hls/1/101/720p/index.m3u8',
          hls_480p_url: '/storage/hls/1/101/480p/index.m3u8',
        }}
      />,
    )

    const select = screen.getByLabelText('切换清晰度') as HTMLSelectElement
    expect(select.value).toBe('480p')
  })
})
