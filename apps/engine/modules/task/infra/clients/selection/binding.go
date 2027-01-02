package selection

import "github.com/legrch/farol/apps/engine/modules/task/domain/task"

func (s ProfileSelection) Binding() task.Binding { return s.Selection.Binding }
