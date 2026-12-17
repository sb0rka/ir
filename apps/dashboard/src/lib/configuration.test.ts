import { describe, expect, it } from 'vitest'
import { beautifyConfiguration, parseConfiguration, setSourceField } from './configuration'

describe('source JSON configuration', () => {
  it('preserves names and string values including whitespace and prototype names', () => {
    const result = parseConfiguration('[{"name":"pt-maxpatrol-siem","CorePortalCookie":"  exact  ","idsrv.session":"value","__proto__":"safe"},{"name":"pt-nad","sessionid":"nad"},{"name":"__proto__","custom":"safe"}]')
    expect(result['pt-maxpatrol-siem'].CorePortalCookie).toBe('  exact  ')
    expect(result['pt-maxpatrol-siem']['idsrv.session']).toBe('value')
    expect(result['pt-maxpatrol-siem'].__proto__).toBe('safe')
    expect(result['pt-nad'].sessionid).toBe('nad')
    expect(result.__proto__.custom).toBe('safe')
    expect(parseConfiguration('[]')).toEqual({})
  })
  it.each(['null','{}','[null]','[[]]','[{}]','[{"name":""}]','[{"name":"  "}]','[{"name":1}]','[{"name":"pt-nad","a":null}]','[{"name":"pt-nad","a":1}]','[{"name":"pt-nad","a":{}}]','[{"name":"pt-nad","a":[]}]','[{"name":"pt-nad","a":"x","\\u0061":"y"}]','[{"name":"pt-nad","\\u006eame":"other"}]','[{"name":"pt-nad"},{"name":"pt-\\u006ead"}]','[{"name":"pt-nad"},]','[{"name":"pt-nad",}]','[{"name":"pt-nad"}] {}'])('rejects invalid or ambiguous configuration: %s', (raw) => {
    expect(() => parseConfiguration(raw)).toThrow()
  })
  it('enforces the compact UTF-8 limit including escaped characters', () => {
    const prefix = '[{"name":"pt-nad","a":"'
    const suffix = '"}]'
    const available = 65536 - prefix.length - suffix.length
    expect(() => parseConfiguration(prefix + 'x'.repeat(available) + suffix)).not.toThrow()
    expect(() => parseConfiguration(prefix + 'x'.repeat(available + 1) + suffix)).toThrow('64 КиБ')
    expect(() => parseConfiguration(prefix + '&'.repeat(12000) + suffix)).not.toThrow()
    expect(() => parseConfiguration(prefix + '\\u0061'.repeat(12000) + suffix)).toThrow('64 КиБ')
    expect(() => parseConfiguration(prefix + 'я'.repeat(32768) + suffix)).toThrow('64 КиБ')
    expect(() => parseConfiguration('  \n[\n\t{"name":"pt-nad", "a" : " x y "}\n]  \n')).not.toThrow()
  })
  it('does not include secret fragments in validation errors', () => {
    expect(() => parseConfiguration('[{"name":"pt-nad","a":"private-fragment\\x"}]')).toThrow('Некорректная JSON-строка')
  })
  it('sets and clears one source field without changing the others', () => {
    const raw = '[{"name":"wazuh","username":"reader","password":"secret"},{"name":"pt-nad","sessionid":"nad"}]'
    const updated = setSourceField(raw, 'wazuh', 'note', 'bench')
    expect(parseConfiguration(updated).wazuh.note).toBe('bench')
    expect(parseConfiguration(updated).wazuh.password).toBe('secret')
    expect(parseConfiguration(updated)['pt-nad'].sessionid).toBe('nad')
    const cleared = setSourceField(updated, 'wazuh', 'note', '')
    expect(parseConfiguration(cleared).wazuh.note).toBeUndefined()
    expect(parseConfiguration(cleared).wazuh.username).toBe('reader')
  })
  it('accepts an indexes array and rejects an ambiguous mix with the legacy index field', () => {
    const parsed = parseConfiguration('[{"name":"wazuh","username":"reader","indexes":[{"name":" wazuh-alerts-* ","document_id_field":"_id"},{"name":"bench-events-otrf-apt29-day1","document_id_field":"id"}]}]')
    expect(parsed.wazuh.username).toBe('reader')
    expect(parsed.wazuh.index).toBeUndefined()
    expect(() => parseConfiguration('[{"name":"wazuh","index":"bench-events-*","document_id_field":"id"}]')).toThrow('не соответствует')
    expect(() => parseConfiguration('[{"name":"wazuh","index":"a","indexes":[{"name":"b"}]}]')).toThrow('вместе')
    expect(() => parseConfiguration('[{"name":"wazuh","indexes":[]}]')).toThrow('пустым')
    expect(() => parseConfiguration('[{"name":"wazuh","indexes":[{"name":"a"},{"name":"a"}]}]')).toThrow('повторяющееся имя индекса')
    expect(() => parseConfiguration('[{"name":"wazuh","indexes":[{"name":"a","extra":"x"}]}]')).toThrow('только name')
  })
  it('pretty-prints a valid configuration with two-space indentation', () => {
    const raw = '[{"name":"wazuh","username":"reader","indexes":[{"name":"wazuh-alerts-*","document_id_field":"_id"}]}]'
    const pretty = beautifyConfiguration(raw)
    expect(pretty).toBe(JSON.stringify(JSON.parse(raw), null, 2))
    expect(pretty).toContain('\n  {')
    expect(parseConfiguration(pretty).wazuh.username).toBe('reader')
    expect(() => beautifyConfiguration('[{"name":"wazuh","index":"a"}]')).toThrow('не соответствует')
  })
  it('rejects an unknown source, the name key, and a duplicate document', () => {
    expect(() => setSourceField('[{"name":"wazuh","username":"a"}]', 'other', 'note', 'x')).toThrow('Источник не найден')
    expect(() => setSourceField('[{"name":"wazuh","username":"a"}]', 'wazuh', 'name', 'other')).toThrow('Нельзя менять имя источника')
    expect(() => setSourceField('[{"name":"wazuh","a":"1","a":"2"}]', 'wazuh', 'note', 'x')).toThrow('повторяющийся ключ')
  })
})
