# Excel · XLSX 读写

导入路径为 `go.catchadmin.com/catchadmin/excel`。一个结构体描述一行。模板与导出按声明顺序写列，只使用带 `excel` 标签的公开字段，忽略空标签和 `excel:"-"`。

```go
type PositionRow struct {
	Name string `excel:"岗位名称"`
	Code string `excel:"岗位编码"`
	Sort int32  `excel:"排序"`
}
```

## 模板和导出

每次调用向一个独立的 `io.Writer` 写一个 XLSX 文件。用 `excel.Template[PositionRow](dst)` 生成空模板。模板将字符串列（含 `*string`）预设为文本格式，方便直接填写带前导零的编码。模板和导入共用字段校验，遇到无法导入的类型会在写出前返回错误。已有切片时直接调用 `excel.Export(ctx, dst, rows)`。两者都支持 `excel.WithSheetName("岗位")`。

导出数据库记录时，先把操作人可见范围、列表筛选和稳定排序应用到查询上。把模型的 `Chunk` 结果和行转换函数交给 `ExportBatches`。

```go
func exportPositions(ctx context.Context, dst io.Writer, query *model.Builder[models.Position]) (excel.Result, error) {
	return excel.ExportBatches(ctx, dst, query.Chunk(ctx, 1000), func(p models.Position) PositionRow {
		row := PositionRow{Name: p.Name, Sort: p.Sort}
		if p.Code != nil {
			row.Code = *p.Code
		}
		return row
	}, excel.WithSheetName("岗位"))
}
```

`ExportBatches` 接收任意 `iter.Seq2[[]M, error]`。数据源返回错误时停止取数并返回该错误。空查询仍生成表头。

模板、普通导出、分批导出和失败明细都限制每个单元格最多写入 32,767 个 UTF-16 代码单元。一个常用汉字占 1 个，😀 占 2 个。超限时停止写出，错误中包含工作表行号和列名。

## 导入和纠错

默认读第一张表，也可用 `WithSheetName` 指定。第一行是表头，按标题匹配，允许换序。缺少声明的列或存在重复标题时，保存回调不会执行。忽略多余列和所有映射列都为空白的行。

```go
func importPositions(ctx context.Context, src io.Reader, failures io.Writer,
	save func(context.Context, PositionRow) error, report excel.Progress,
) (excel.Result, error) {
	return excel.Import(ctx, src, func(ctx context.Context, row PositionRow) error {
		if strings.TrimSpace(row.Name) == "" {
			return excel.Reject("请填写岗位名称")
		}
		return save(ctx, row)
	}, excel.WithFailures(failures), excel.WithProgress(report))
}
```

| 回调结果 | 行为 |
| --- | --- |
| `nil` | 计入成功行，继续读取 |
| `excel.Reject(message)`、用单个 `%w` 包装的拒绝错误或单元格转换失败 | 计入失败行，继续读取 |
| `errors.Join` 等组合错误及其他错误 | 立即停止，保留完整错误链并返回已处理行数。调用方决定已写入的数据是否回滚 |

同一行有多个字段转换失败时，按结构体声明顺序合并原因，该行只计一次失败，且不会调用保存回调。设置 `WithFailures` 后，导入正常结束且有失败行时才写出失败工作簿。它沿用原工作表名称，字符串列与模板一样预设为文本格式，保留映射列读到的值并附加「原行号」「失败原因」。遇到同名业务列时，附加列自动加上「（2）」「（3）」等后缀，修正后可直接重传。错误文案会出现在明细里，请使用适合展示给操作人的内容。

## 单元格和进度

- 支持字符串、布尔、有符号和无符号整数、浮点数以及这些类型的指针字段。数值和布尔列先去掉首尾空白，再转换。空单元格和只含空白的数值、布尔列保留零值或 `nil`。字符串和自定义文本转换保留原始空白。所有映射列都为空白时仍跳过整行。
- 数值列按工作簿存储的值转换。显示为 `12%` 的数值读作 `0.12`。整数列接受 `12.0`、`1.2E+1` 这类值恰好为整数的写法，仍按字段类型检查范围。存储值 `4.7` 即使显示为 `5`，导入整数列也会报行错误。浮点列只接受有限数值，遇到 `NaN` 或正负无穷时该行失败，继续处理下一行。超过 15 位的整数导出为文本，避免舍入。
- 编码、手机号等用 `string`，使用外部工作簿时建议将这些列设为文本再填写。字符串列也能保留 `00000` 等格式补出的前导零。
- 公式只读取工作簿中的缓存结果，包括 `0`。缺少缓存或结果为空字符串时，按空单元格处理。所有映射列都为空白时跳过整行。导入前请将需要保留的公式结果粘贴为值。字符串列中的 `【请填写公式结果】` 按普通文本导入。
- 自定义字段优先使用 `encoding.TextMarshaler` 和 `encoding.TextUnmarshaler`。例如 `time.Time` 按 RFC 3339 文本读写，业务日期格式可以定义自己的文本转换方法。`UnmarshalText` 返回的错误只写原因，如「必须是启用或禁用」。导入器会补上列名，失败明细中显示「状态：必须是启用或禁用」。
- `Result.Total` 等于 `Succeeded + Failed`。`WithProgress(func(excel.Result))` 接收累计值。普通导出和导入每 1,000 行报告一次，结束时补报不足一批的部分。分批导出每个非空批次报告一次。
- 处理循环在行间检查上下文取消。计数代表处理进度，最终写入仍可能失败，发布文件前需检查返回的错误。输入输出流由调用方关闭。
- 工作表逐行读写。只有常规、文本或字体样式时按原值读取一次。工作簿包含其他数字格式且有字符串列时，额外读取显示值以保留格式补出的前导零。Excelize 的 `OpenReader` 与 `Write` 会在内存里缓冲压缩工作簿。

[核心实现](../excel/) · [读写与纠错测试](../tests/excel/) · [HTTP 入口与异步任务](09-tasks.md)
