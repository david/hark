package core

import "uuid"

type Tag struct {
	value string
}

func NewTag(entity string, id uuid.UUID) Tag {
	return Tag{entity + ":" + id.String()}
}

func NewRoleTag(role string, id uuid.UUID) Tag {
	return Tag{role + ":" + id.String()}
}

func (t Tag) String() string {
	return t.value
}

func tagStrings(tags []Tag) []string {
	var values []string
	for _, tag := range tags {
		values = append(values, tag.value)
	}
	return values
}
